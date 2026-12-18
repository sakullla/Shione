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
  SegmentedControl,
  Select,
  Toggle,
} from "@/components/ui";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import {
  DEFAULT_SPEED_THRESHOLDS_MBPS,
  mbpsToDisplayValue,
  normalizeSpeedUnit,
} from "@/lib/speedUnit";
import type {
  ReportPreferences,
  ReportStyle,
  SingleNodeView,
  SpeedUnit,
  SystemSettingsView,
} from "@/types/api";

const COLOR_PRESETS: {
  id: "default" | "vivid" | "high_contrast" | "ocean_grad";
  label: string;
  desc: string;
  lightLatency: string[];
  darkLatency: string[];
  lightSpeed: string[];
  darkSpeed: string[];
}[] = [
  {
    id: "default",
    label: "默认热力",
    desc: "六段全格热力分级（冷蓝→翠绿→暖金→珊瑚橙→极速玫红）",
    lightLatency: ["#065F46", "#075985", "#3F6212", "#854D0E", "#9A3412", "#9F1239"],
    darkLatency: ["#6EE7B7", "#7DD3FC", "#BEF264", "#FDE047", "#FDBA74", "#FDA4AF"],
    lightSpeed: ["#334155", "#075985", "#065F46", "#713F12", "#7C2D12", "#881337"],
    darkSpeed: ["#CBD5E1", "#7DD3FC", "#6EE7B7", "#FDE047", "#FDBA74", "#F9A8D4"],
  },
  {
    id: "vivid",
    label: "鲜明分级",
    desc: "六段渐变色阶 + 单元格浅底着色，一目了然",
    lightLatency: ["#047857", "#15803D", "#4D7C0F", "#B45309", "#C2410C", "#BE123C"],
    darkLatency: ["#34D399", "#4ADE80", "#A3E635", "#FBBF24", "#FB923C", "#FB7185"],
    lightSpeed: ["#475569", "#B45309", "#0369A1", "#0F766E", "#047857", "#6D28D9"],
    darkSpeed: ["#94A3B8", "#FBBF24", "#38BDF8", "#2DD4BF", "#34D399", "#C084FC"],
  },
  {
    id: "high_contrast",
    label: "高对比度",
    desc: "强对比纯文字色阶，适合投影与高密矩阵",
    lightLatency: ["#065F46", "#166534", "#3F6212", "#92400E", "#9A3412", "#9F1239"],
    darkLatency: ["#6EE7B7", "#86EFAC", "#D9F99D", "#FDE047", "#FDBA74", "#FDA4AF"],
    lightSpeed: ["#334155", "#92400E", "#075985", "#115E59", "#065F46", "#3730A3"],
    darkSpeed: ["#CBD5E1", "#FDE047", "#7DD3FC", "#5EEAD4", "#6EE7B7", "#C7D2FE"],
  },
  {
    id: "ocean_grad",
    label: "汐海渐变",
    desc: "青蓝海潮渐变色阶，适配深海与亮色主题",
    lightLatency: ["#0E7490", "#0F766E", "#0369A1", "#B45309", "#C2410C", "#BE123C"],
    darkLatency: ["#22D3EE", "#2DD4BF", "#38BDF8", "#FCD34D", "#FB923C", "#FB7185"],
    lightSpeed: ["#475569", "#0F766E", "#0E7490", "#0369A1", "#1D4ED8", "#4338CA"],
    darkSpeed: ["#94A3B8", "#5EEAD4", "#22D3EE", "#38BDF8", "#60A5FA", "#818CF8"],
  },
];

function parseNumberThresholds(
  raw: string,
  integerOnly: boolean,
  maxVal: number
): { values: number[]; error: string } {
  const clean = raw.trim();
  if (!clean) return { values: [], error: "" };
  const parts = clean
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
  if (parts.length < 2 || parts.length > 5) {
    return { values: [], error: t("需填写 2–5 个严格递增的正数阈值，或留空使用预设默认。") };
  }
  const nums: number[] = [];
  for (const p of parts) {
    const n = Number(p);
    if (
      !Number.isFinite(n) ||
      n <= 0 ||
      n > maxVal ||
      (integerOnly && !Number.isInteger(n))
    ) {
      return { values: [], error: t("阈值「{0}」格式无效。", p) };
    }
    if (nums.length > 0 && n <= nums[nums.length - 1]) {
      return { values: [], error: t("阈值必须严格递增。") };
    }
    nums.push(n);
  }
  return { values: nums, error: "" };
}

function pickScaleColor(
  scale: string[],
  bucketIndex: number,
  bucketCount: number
): string {
  if (scale.length === 0) return "currentColor";
  if (bucketCount <= 1) return scale[0];
  const idx = Math.min(
    scale.length - 1,
    Math.round((bucketIndex / (bucketCount - 1)) * (scale.length - 1))
  );
  return scale[idx];
}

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
  const [latencyThresholdsText, setLatencyThresholdsText] = useState<string>(
    () => (settings.report_defaults?.latency_thresholds || []).join(", ")
  );
  const [speedThresholdsText, setSpeedThresholdsText] = useState<string>(() =>
    (settings.report_defaults?.speed_thresholds || []).join(", ")
  );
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
    setLatencyThresholdsText(
      (settings.report_defaults?.latency_thresholds || []).join(", ")
    );
    setSpeedThresholdsText(
      (settings.report_defaults?.speed_thresholds || []).join(", ")
    );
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

  const parsedLatency = parseNumberThresholds(latencyThresholdsText, true, 60000);
  const parsedSpeed = parseNumberThresholds(speedThresholdsText, false, 100000);

  async function saveReportDefaults(e: React.FormEvent) {
    e.preventDefault();
    if (parsedLatency.error) {
      toast(`${t("延迟分段阈值")}：${parsedLatency.error}`, "error");
      return;
    }
    if (parsedSpeed.error) {
      toast(`${t("速度分段阈值")}：${parsedSpeed.error}`, "error");
      return;
    }
    setSavingReport(true);
    try {
      const payload: ReportPreferences = {
        ...reportPrefs,
        style:
          reportPrefs.style === "classic" || reportPrefs.style === "minimal"
            ? reportPrefs.style
            : "modern",
        speed_unit: normalizeSpeedUnit(reportPrefs.speed_unit),
        single_node_view:
          reportPrefs.single_node_view === "table" ? "table" : "card",
        watermark_enabled: Boolean(reportPrefs.watermark_enabled),
        watermark_text: (reportPrefs.watermark_text || "").trim(),
        watermark_opacity: Math.min(
          35,
          Math.max(0, Math.round(Number(reportPrefs.watermark_opacity ?? 10)))
        ),
        color_preset: reportPrefs.color_preset || "default",
        latency_thresholds: parsedLatency.values,
        speed_thresholds: parsedSpeed.values,
      };
      await apiPut("/v1/admin/settings/report", payload);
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

          <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-3">
            <div className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认视觉风格")}</span>
              <SegmentedControl<ReportStyle>
                size="sm"
                fullWidth
                ariaLabel={t("默认视觉风格")}
                value={
                  reportPrefs.style === "classic" ||
                  reportPrefs.style === "minimal"
                    ? reportPrefs.style
                    : "modern"
                }
                onChange={(v) => setReportPrefs((p) => ({ ...p, style: v }))}
                options={[
                  { value: "modern", label: t("现代热力") },
                  { value: "classic", label: t("经典饱满") },
                  { value: "minimal", label: t("克制极简") },
                ]}
              />
            </div>

            <div className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认速度单位")}</span>
              <SegmentedControl<SpeedUnit>
                size="sm"
                fullWidth
                ariaLabel={t("默认速度单位")}
                value={normalizeSpeedUnit(reportPrefs.speed_unit)}
                onChange={(v) =>
                  setReportPrefs((p) => ({ ...p, speed_unit: v }))
                }
                options={[
                  { value: "MB/s", label: "MB/s" },
                  { value: "Mbps", label: "Mbps" },
                ]}
              />
            </div>

            <div className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("单节点默认视图")}</span>
              <SegmentedControl<SingleNodeView>
                size="sm"
                fullWidth
                ariaLabel={t("单节点默认视图")}
                value={
                  reportPrefs.single_node_view === "table" ? "table" : "card"
                }
                onChange={(v) =>
                  setReportPrefs((p) => ({ ...p, single_node_view: v }))
                }
                options={[
                  { value: "card", label: t("详单卡片") },
                  { value: "table", label: t("紧凑表格") },
                ]}
              />
            </div>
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

          {/* Diagonal Watermark & Color Grading Settings */}
          <div className="space-y-4 rounded-2xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-4">
            <div className="space-y-3">
              <Toggle
                checked={Boolean(reportPrefs.watermark_enabled)}
                onChange={(v) =>
                  setReportPrefs((p) => ({
                    ...p,
                    watermark_enabled: v,
                    watermark_opacity: p.watermark_opacity || 10,
                  }))
                }
                label={t("启用斜向平铺防盗水印")}
                description={t(
                  "在矩阵图、单节点详单与拓扑图上叠加 -28° 半透明平铺水印，保护截图归属且不影响阅读。"
                )}
              />

              {reportPrefs.watermark_enabled && (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("水印文案（最多 64 字，留空使用品牌名）")}</span>
                    <input
                      type="text"
                      maxLength={64}
                      value={reportPrefs.watermark_text || ""}
                      onChange={(e) =>
                        setReportPrefs((p) => ({
                          ...p,
                          watermark_text: e.target.value,
                        }))
                      }
                      placeholder={reportPrefs.brand || "Shione"}
                      className="field-input"
                    />
                  </label>
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <div className="flex items-center justify-between">
                      <span>{t("水印透明度 (1%–35%)")}</span>
                      <span className="font-mono text-[var(--brand-ink)] tabular-nums">
                        {reportPrefs.watermark_opacity || 10}%
                      </span>
                    </div>
                    <input
                      type="range"
                      min={1}
                      max={35}
                      value={reportPrefs.watermark_opacity || 10}
                      onChange={(e) =>
                        setReportPrefs((p) => ({
                          ...p,
                          watermark_opacity: Number(e.target.value),
                        }))
                      }
                      className="mt-2 w-full accent-[var(--brand)]"
                    />
                  </label>
                </div>
              )}
            </div>

            <div className="space-y-2.5 border-t border-[var(--line)] pt-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-[var(--ink)]">
                  {t("延迟 / 速度分段配色预设")}
                </span>
                <span className="text-[11px] text-[var(--muted)]">
                  {t("控制 PNG 矩阵与单节点卡的数值分段着色风格")}
                </span>
              </div>
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
                {COLOR_PRESETS.map((preset) => {
                  const active =
                    (reportPrefs.color_preset || "default") === preset.id;
                  const darkTheme =
                    reportPrefs.theme === "dark" ||
                    reportPrefs.theme === "ocean";
                  const swatches = darkTheme
                    ? preset.darkLatency
                    : preset.lightLatency;
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      aria-pressed={active}
                      onClick={() =>
                        setReportPrefs((p) => ({
                          ...p,
                          color_preset: preset.id,
                        }))
                      }
                      className={`flex flex-col items-start rounded-xl border p-3 text-left transition-all ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)]/70 ring-1 ring-inset ring-[var(--brand-line)]"
                          : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                      }`}
                    >
                      <span className="text-xs font-semibold text-[var(--ink)]">
                        {t(preset.label)}
                      </span>
                      <span className="mt-1 text-[11px] leading-snug text-[var(--muted)]">
                        {t(preset.desc)}
                      </span>
                      <div className="mt-2.5 flex w-full gap-1">
                        {swatches.map((hex, idx) => (
                          <span
                            key={idx}
                            className="h-2 flex-1 rounded-full"
                            style={{ backgroundColor: hex }}
                          />
                        ))}
                      </div>
                    </button>
                  );
                })}
              </div>

              <div className="grid grid-cols-1 gap-3 pt-1 sm:grid-cols-2">
                <div className="space-y-1">
                  <label className="block text-xs font-medium text-[var(--ink-2)]">
                    {t("自定义延迟分段阈值 (ms，逗号分隔 2–5 个)")}
                  </label>
                  <input
                    type="text"
                    value={latencyThresholdsText}
                    onChange={(e) => setLatencyThresholdsText(e.target.value)}
                    placeholder="100, 200, 350, 600"
                    className="field-input font-mono text-xs"
                  />
                  {parsedLatency.error && (
                    <p className="text-[11px] text-[var(--bad)]">
                      {parsedLatency.error}
                    </p>
                  )}
                </div>
                <div className="space-y-1">
                  <label className="block text-xs font-medium text-[var(--ink-2)]">
                    {t("自定义速度分段阈值 (Mbps，逗号分隔 2–5 个)")}
                  </label>
                  <input
                    type="text"
                    value={speedThresholdsText}
                    onChange={(e) => setSpeedThresholdsText(e.target.value)}
                    placeholder="10, 50, 150, 300, 600"
                    className="field-input font-mono text-xs"
                  />
                  {parsedSpeed.error && (
                    <p className="text-[11px] text-[var(--bad)]">
                      {parsedSpeed.error}
                    </p>
                  )}
                </div>
              </div>
            </div>

            {/* Live Visual Preview Card */}
            {(() => {
              const activePreset =
                COLOR_PRESETS.find(
                  (p) => p.id === (reportPrefs.color_preset || "default")
                ) || COLOR_PRESETS[0];
              const tKey = reportPrefs.theme || "light";
              const isDark = tKey === "dark" || tKey === "ocean";
              const previewBg =
                tKey === "dark"
                  ? "#0F172A"
                  : tKey === "ocean"
                    ? "#082032"
                    : tKey === "paper"
                      ? "#FAF8F5"
                      : "#FFFFFF";
              const previewInk = isDark ? "#F1F5F9" : "#0F172A";
              const latScale = isDark
                ? activePreset.darkLatency
                : activePreset.lightLatency;
              const spdScale = isDark
                ? activePreset.darkSpeed
                : activePreset.lightSpeed;
              const latTh =
                parsedLatency.values.length >= 2
                  ? parsedLatency.values
                  : [100, 200, 350, 600];
              const spdTh =
                parsedSpeed.values.length >= 2
                  ? parsedSpeed.values
                  : [...DEFAULT_SPEED_THRESHOLDS_MBPS];
              const previewUnit = normalizeSpeedUnit(reportPrefs.speed_unit);
              const fmtSpdTh = (mbps: number) => {
                const v = mbpsToDisplayValue(mbps, previewUnit);
                return Number.isInteger(v) ? String(v) : Number(v.toFixed(2)).toString();
              };
              const latLabels = [
                `<${latTh[0]}ms`,
                ...latTh
                  .slice(0, -1)
                  .map((v, i) => `${v}-${latTh[i + 1]}ms`),
                `≥${latTh[latTh.length - 1]}ms`,
              ];
              const spdLabels = [
                `<${fmtSpdTh(spdTh[0])}`,
                ...spdTh
                  .slice(0, -1)
                  .map((v, i) => `${fmtSpdTh(v)}-${fmtSpdTh(spdTh[i + 1])}`),
                `≥${fmtSpdTh(spdTh[spdTh.length - 1])}`,
              ];
              const wmText =
                (reportPrefs.watermark_text || "").trim() ||
                (reportPrefs.brand || "").trim() ||
                "Shione";
              const wmOpacity = Math.min(
                35,
                Math.max(1, Number(reportPrefs.watermark_opacity || 10))
              );

              return (
                <div
                  className="relative overflow-hidden rounded-xl border border-[var(--line-strong)] p-4 transition-colors"
                  style={{ backgroundColor: previewBg, color: previewInk }}
                >
                  {reportPrefs.watermark_enabled && (
                    <div
                      aria-hidden="true"
                      className="pointer-events-none absolute -inset-8 flex flex-wrap items-center justify-center gap-8 overflow-hidden select-none"
                      style={{
                        transform: "rotate(-28deg)",
                        opacity: wmOpacity / 100,
                      }}
                    >
                      {Array.from({ length: 12 }).map((_, i) => (
                        <span
                          key={i}
                          className="whitespace-nowrap text-sm font-bold tracking-wider"
                        >
                          {wmText}
                        </span>
                      ))}
                    </div>
                  )}

                  <div className="relative space-y-2.5 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-semibold">
                        {t("实时视觉预览")} · {t(activePreset.label)}
                      </span>
                      <span className="text-[11px] opacity-70">
                        {reportPrefs.watermark_enabled
                          ? t("水印 {0}%", wmOpacity)
                          : t("无水印")}
                      </span>
                    </div>

                    <div className="space-y-1">
                      <div className="text-[10.5px] opacity-75">
                        {t("延迟色阶")}
                      </div>
                      <div className="flex flex-wrap gap-1.5 tabular-nums">
                        {latLabels.map((lbl, idx) => {
                          const c = pickScaleColor(
                            latScale,
                            idx,
                            latLabels.length
                          );
                          return (
                            <span
                              key={lbl}
                              className="rounded-md px-2 py-0.5 font-mono text-[11px] font-semibold"
                              style={{
                                color: c,
                                backgroundColor: `${c}1f`,
                                border: `1px solid ${c}44`,
                              }}
                            >
                              {lbl}
                            </span>
                          );
                        })}
                      </div>
                    </div>

                    <div className="space-y-1">
                      <div className="text-[10.5px] opacity-75">
                        {t("速度色阶")} ({previewUnit})
                      </div>
                      <div className="flex flex-wrap gap-1.5 tabular-nums">
                        {spdLabels.map((lbl, idx) => {
                          const c = pickScaleColor(
                            spdScale,
                            idx,
                            spdLabels.length
                          );
                          return (
                            <span
                              key={lbl}
                              className="rounded-md px-2 py-0.5 font-mono text-[11px] font-semibold"
                              style={{
                                color: c,
                                backgroundColor: `${c}1f`,
                                border: `1px solid ${c}44`,
                              }}
                            >
                              {lbl}
                            </span>
                          );
                        })}
                      </div>
                    </div>
                  </div>
                </div>
              );
            })()}
          </div>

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
