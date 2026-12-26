import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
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
  AlertBanner,
  Badge,
  Card,
  SegmentedControl,
  Select,
  Toggle,
} from "@/components/ui";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import {
  ReportColorControls,
  ReportVisualPreview,
} from "@/components/report";
import {
  MAX_CUSTOM_THRESHOLDS,
  MIN_CUSTOM_THRESHOLDS,
  normalizeReportColorPreset,
  normalizeReportLatencyColor,
  normalizeReportSpeedColor,
  normalizeReportStyle,
  normalizeScaleTiers,
} from "@/lib/colorScales";
import {
  displayValueToMbps,
  formatThresholdNumber,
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
  if (
    parts.length < MIN_CUSTOM_THRESHOLDS ||
    parts.length > MAX_CUSTOM_THRESHOLDS
  ) {
    return {
      values: [],
      error: t("需填写 2–8 个严格递增的正数阈值，或留空使用当前档位默认。"),
    };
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

function formatSpeedThresholdsForUnit(
  mbpsList: readonly number[] | undefined,
  unit: SpeedUnit
): string {
  if (!Array.isArray(mbpsList) || mbpsList.length === 0) return "";
  return mbpsList
    .map((mbps) => formatThresholdNumber(mbpsToDisplayValue(mbps, unit)))
    .join(", ");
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
    formatSpeedThresholdsForUnit(
      settings.report_defaults?.speed_thresholds,
      normalizeSpeedUnit(settings.report_defaults?.speed_unit)
    )
  );
  const [savingReport, setSavingReport] = useState(false);
  const [reportSaveError, setReportSaveError] = useState("");

  const [retDays, setRetDays] = useState<number>(settings.retention?.days ?? 7);
  const [customDays, setCustomDays] = useState<string>(
    settings.retention?.days && settings.retention.days > 0
      ? String(settings.retention.days)
      : "14"
  );
  const [customDaysError, setCustomDaysError] = useState("");
  const [retError, setRetError] = useState("");
  const [retSaving, setRetSaving] = useState(false);
  const [purging, setPurging] = useState(false);

  const savedReportLatencyText = useMemo(
    () => (settings.report_defaults?.latency_thresholds || []).join(", "),
    [settings.report_defaults?.latency_thresholds]
  );
  const savedReportSpeedText = useMemo(
    () =>
      formatSpeedThresholdsForUnit(
        settings.report_defaults?.speed_thresholds,
        normalizeSpeedUnit(settings.report_defaults?.speed_unit)
      ),
    [
      settings.report_defaults?.speed_thresholds,
      settings.report_defaults?.speed_unit,
    ]
  );

  const resetReportDefaults = useCallback(() => {
    setReportPrefs({ ...(settings.report_defaults || {}) });
    setLatencyThresholdsText(savedReportLatencyText);
    setSpeedThresholdsText(savedReportSpeedText);
    setReportSaveError("");
  }, [settings.report_defaults, savedReportLatencyText, savedReportSpeedText]);

  useEffect(() => {
    resetReportDefaults();
    setRetDays(settings.retention?.days ?? 7);
    if (settings.retention?.days && settings.retention.days > 0) {
      setCustomDays(String(settings.retention.days));
    }
    setCustomDaysError("");
    setRetError("");
  }, [settings, resetReportDefaults]);

  const reportDirty = useMemo(
    () =>
      JSON.stringify(reportPrefs) !==
        JSON.stringify(settings.report_defaults || {}) ||
      latencyThresholdsText.trim() !== savedReportLatencyText.trim() ||
      speedThresholdsText.trim() !== savedReportSpeedText.trim(),
    [
      reportPrefs,
      settings.report_defaults,
      latencyThresholdsText,
      savedReportLatencyText,
      speedThresholdsText,
      savedReportSpeedText,
    ]
  );

  useEffect(() => {
    if (focusRetention && retentionRef.current) {
      retentionRef.current.scrollIntoView({
        behavior: "smooth",
        block: "start",
      });
    }
  }, [focusRetention]);

  const activeSpeedUnit = normalizeSpeedUnit(reportPrefs.speed_unit);
  const parsedLatency = parseNumberThresholds(latencyThresholdsText, true, 60000);
  const parsedSpeedDisplay = parseNumberThresholds(
    speedThresholdsText,
    false,
    activeSpeedUnit === "MB/s" ? 12500 : 100000
  );
  const parsedSpeedMbps = parsedSpeedDisplay.values.map((v) =>
    Number(displayValueToMbps(v, activeSpeedUnit).toFixed(4))
  );

  function handleSpeedUnitChange(nextUnit: SpeedUnit) {
    const prevUnit = normalizeSpeedUnit(reportPrefs.speed_unit);
    if (nextUnit !== prevUnit && speedThresholdsText.trim()) {
      const parsed = parseNumberThresholds(
        speedThresholdsText,
        false,
        prevUnit === "MB/s" ? 12500 : 100000
      );
      if (!parsed.error && parsed.values.length > 0) {
        const mbpsList = parsed.values.map((v) => displayValueToMbps(v, prevUnit));
        setSpeedThresholdsText(formatSpeedThresholdsForUnit(mbpsList, nextUnit));
      }
    }
    setReportPrefs((p) => ({ ...p, speed_unit: nextUnit }));
  }

  async function saveReportDefaults(e: React.FormEvent) {
    e.preventDefault();
    setReportSaveError("");
    if (parsedLatency.error) {
      const msg = `${t("延迟分段阈值")}：${parsedLatency.error}`;
      setReportSaveError(msg);
      toast(msg, "error");
      return;
    }
    if (parsedSpeedDisplay.error) {
      const msg = `${t("速度分段阈值")}：${parsedSpeedDisplay.error}`;
      setReportSaveError(msg);
      toast(msg, "error");
      return;
    }
    setSavingReport(true);
    try {
      const payload: ReportPreferences = {
        ...reportPrefs,
        style: normalizeReportStyle(reportPrefs.style),
        speed_unit: activeSpeedUnit,
        single_node_view:
          reportPrefs.single_node_view === "table" ? "table" : "card",
        watermark_enabled: Boolean(reportPrefs.watermark_enabled),
        watermark_text: (reportPrefs.watermark_text || "").trim(),
        watermark_opacity: Math.min(
          35,
          Math.max(0, Math.round(Number(reportPrefs.watermark_opacity ?? 10)))
        ),
        color_preset: normalizeReportColorPreset(reportPrefs.color_preset),
        latency_color: normalizeReportLatencyColor(reportPrefs.latency_color),
        speed_color: normalizeReportSpeedColor(reportPrefs.speed_color),
        scale_tiers: normalizeScaleTiers(reportPrefs.scale_tiers),
        latency_thresholds: parsedLatency.values,
        speed_thresholds: parsedSpeedMbps,
      };
      await apiPut("/v1/admin/settings/report", payload);
      toast(t("默认报告外观已保存。"), "ok");
      await onReload();
    } catch (err) {
      const msg =
        err instanceof Error ? err.message : t("保存默认外观失败");
      setReportSaveError(msg);
      toast(msg, "error");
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

    setRetError("");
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
      const msg = e instanceof Error ? e.message : t("保存留存策略失败");
      setRetError(msg);
      toast(msg, "error");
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
    setRetError("");
    setPurging(true);
    try {
      const res = await apiPost<{ purged?: number }>(
        "/v1/admin/retention/purge",
        { all }
      );
      toast(t("已清理 {0} 条记录。", res.purged ?? 0), "ok");
      await onReload();
    } catch (e) {
      const msg = e instanceof Error ? e.message : t("清理失败");
      setRetError(msg);
      toast(msg, "error");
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
        actions={
          reportDirty ? <Badge tone="warn">{t("未保存变更")}</Badge> : undefined
        }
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
                value={activeSpeedUnit}
                onChange={handleSpeedUnitChange}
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
          <div className="space-y-4 border-t border-[var(--line)] pt-4">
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

            <div className="border-t border-[var(--line)] pt-4">
              <ReportColorControls
                mode="admin"
                theme={reportPrefs.theme || "light"}
                style={reportPrefs.style || "modern"}
                speedUnit={activeSpeedUnit}
                colorPreset={reportPrefs.color_preset || "default"}
                onColorPresetChange={(v) =>
                  setReportPrefs((p) => ({ ...p, color_preset: v }))
                }
                latencyColor={reportPrefs.latency_color || "follow"}
                onLatencyColorChange={(v) =>
                  setReportPrefs((p) => ({ ...p, latency_color: v }))
                }
                speedColor={reportPrefs.speed_color || "follow"}
                onSpeedColorChange={(v) =>
                  setReportPrefs((p) => ({ ...p, speed_color: v }))
                }
                scaleTiers={normalizeScaleTiers(reportPrefs.scale_tiers)}
                onScaleTiersChange={(v) =>
                  setReportPrefs((p) => ({ ...p, scale_tiers: v }))
                }
                latencyThresholdsText={latencyThresholdsText}
                onLatencyThresholdsTextChange={setLatencyThresholdsText}
                latencyThresholdsError={parsedLatency.error}
                speedThresholdsText={speedThresholdsText}
                onSpeedThresholdsTextChange={setSpeedThresholdsText}
                speedThresholdsError={parsedSpeedDisplay.error}
                onResetThresholds={() => {
                  setLatencyThresholdsText("");
                  setSpeedThresholdsText("");
                }}
              />
            </div>

            {/* Dual-Layer WYSIWYG Live Visual Preview */}
            <ReportVisualPreview
              theme={reportPrefs.theme || "light"}
              style={reportPrefs.style || "modern"}
              speedUnit={activeSpeedUnit}
              colorPreset={reportPrefs.color_preset || "default"}
              latencyColor={reportPrefs.latency_color || "follow"}
              speedColor={reportPrefs.speed_color || "follow"}
              scaleTiers={normalizeScaleTiers(reportPrefs.scale_tiers)}
              latencyThresholds={
                parsedLatency.values.length >= 2
                  ? parsedLatency.values
                  : undefined
              }
              speedThresholds={
                parsedSpeedMbps.length >= 2 ? parsedSpeedMbps : undefined
              }
              watermarkEnabled={Boolean(reportPrefs.watermark_enabled)}
              watermarkText={reportPrefs.watermark_text || ""}
              watermarkOpacity={reportPrefs.watermark_opacity || 10}
              brand={reportPrefs.brand || ""}
            />
          </div>

          {reportSaveError && (
            <AlertBanner tone="bad">{reportSaveError}</AlertBanner>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] pt-4">
            <span className="text-xs text-[var(--muted)]">
              {reportDirty ? t("有未保存的修改") : t("配置已同步")}
            </span>
            <div className="flex items-center gap-2">
              {reportDirty && (
                <button
                  type="button"
                  disabled={savingReport}
                  onClick={resetReportDefaults}
                  className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
                >
                  {t("放弃更改")}
                </button>
              )}
              <button
                type="submit"
                disabled={
                  savingReport ||
                  !reportDirty ||
                  Boolean(parsedLatency.error) ||
                  Boolean(parsedSpeedDisplay.error)
                }
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-1.5 text-xs font-semibold"
              >
                {savingReport && (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                )}
                {t("保存默认外观")}
              </button>
            </div>
          </div>
        </form>
      </Card>

      {/* Retention, Geo DB & Privacy */}
      <div ref={retentionRef} className="scroll-mt-16">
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
          {/* Calm Inline Summary Strip */}
          <div className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-1.5 border-b border-[var(--line)] pb-3.5 text-xs text-[var(--muted)] tabular-nums">
            <span>
              {t("已落盘记录")}{" "}
              <strong className="font-semibold text-[var(--ink)]">
                {retention?.stored_tasks ?? 0}
              </strong>
            </span>
            <span aria-hidden="true">·</span>
            <span>
              {t("内存临时任务")}{" "}
              <strong
                className={`font-semibold ${
                  (retention?.ephemeral_tasks ?? 0) > 0
                    ? "text-[var(--info)]"
                    : "text-[var(--ink)]"
                }`}
              >
                {retention?.ephemeral_tasks ?? 0}
              </strong>
            </span>
            <span aria-hidden="true">·</span>
            <span>
              {t("最早落盘记录")}{" "}
              <span className="text-[var(--ink-2)]">
                {retention?.oldest_task_at
                  ? formatDateTime(retention.oldest_task_at)
                  : "—"}
              </span>
            </span>
            <span aria-hidden="true">·</span>
            <span>
              {t("最近清理")}{" "}
              <span className="text-[var(--ink-2)]">
                {retention?.last_cleanup_at
                  ? t(
                      "{0}（清理 {1} 条）",
                      formatDateTime(retention.last_cleanup_at),
                      retention.last_purged_count ?? 0
                    )
                  : "—"}
              </span>
            </span>
          </div>

          {retError && (
            <div className="mb-4">
              <AlertBanner tone="bad">{retError}</AlertBanner>
            </div>
          )}

          {/* Hairline-divided Retention Presets + Custom Days */}
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              {RETENTION_TILES.map((tile) => {
                const active = retDays === tile.days;
                return (
                  <button
                    key={tile.days}
                    type="button"
                    disabled={retSaving}
                    onClick={() => saveRetention(tile.days)}
                    title={t(tile.desc)}
                    className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                        : tile.days === 0
                          ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--bad-line)] hover:text-[var(--bad)]"
                          : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                    }`}
                  >
                    <span>{t(tile.label)}</span>
                    {tile.days === 0 && !active && (
                      <span className="text-[11px] text-[var(--warn)]">
                        · {t("清空历史")}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>

            {RETENTION_TILES.find((tile) => tile.days === retDays) && (
              <p className="text-xs text-[var(--muted)]">
                {t(
                  RETENTION_TILES.find((tile) => tile.days === retDays)!.desc
                )}
              </p>
            )}

            <div className="space-y-2 pt-1 text-xs">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium text-[var(--ink-2)]">
                  {t("自定义保留天数（1–3650）")}：
                </span>
                <input
                  type="number"
                  min={1}
                  max={3650}
                  aria-invalid={Boolean(customDaysError)}
                  value={customDays}
                  onChange={(e) => {
                    setCustomDays(e.target.value);
                    if (customDaysError) setCustomDaysError("");
                  }}
                  className="field-input w-24 py-1 text-xs tabular-nums"
                />
                <button
                  type="button"
                  disabled={retSaving}
                  onClick={() => {
                    const trimmed = customDays.trim();
                    if (!trimmed || !/^\d+$/.test(trimmed)) {
                      setCustomDaysError(
                        t("自定义保留天数需为 1–3650 之间的整数。")
                      );
                      return;
                    }
                    const days = Number(trimmed);
                    if (!Number.isInteger(days) || days < 1 || days > 3650) {
                      setCustomDaysError(
                        t("自定义保留天数需为 1–3650 之间的整数。")
                      );
                      return;
                    }
                    setCustomDaysError("");
                    saveRetention(days);
                  }}
                  className="btn-secondary rounded-lg px-3 py-1 text-xs font-medium"
                >
                  {t("应用天数")}
                </button>
              </div>
              {customDaysError && (
                <p role="alert" className="text-xs font-medium text-[var(--bad)]">
                  {customDaysError}
                </p>
              )}
            </div>
          </div>

          {/* Geo & ASN Database Status — Hairline-divided Section */}
          {(settings.geo || []).length > 0 && (
            <div className="mt-5 border-t border-[var(--line)] pt-4">
              <h3 className="mb-2.5 inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
                <Database className="h-3.5 w-3.5 text-[var(--muted)]" />
                {t("地理与 ASN 数据库状态")}
              </h3>
              <div className="divide-y divide-[var(--line)]">
                {settings.geo!.map((g, i) => (
                  <div
                    key={i}
                    className="flex flex-col gap-1 py-2.5 text-xs first:pt-0 last:pb-0 sm:flex-row sm:items-center sm:justify-between sm:gap-4"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="font-semibold uppercase text-[var(--ink)]">
                          {g.kind}
                        </span>
                        <span
                          className={`truncate font-mono text-[11px] ${
                            g.error && !g.source
                              ? "text-[var(--bad)]"
                              : "text-[var(--muted)]"
                          }`}
                          title={g.source || g.error || ""}
                        >
                          {g.source || g.error || "—"}
                        </span>
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-2.5 tabular-nums">
                      {g.updated_at && (
                        <span className="inline-flex items-center gap-1 text-[11px] text-[var(--muted)]">
                          <Clock className="h-3 w-3" />
                          {formatDateTime(g.updated_at)}
                        </span>
                      )}
                      <Badge dot tone={g.source ? "ok" : "warn"}>
                        {g.source ? t("已加载") : t("未配置")}
                      </Badge>
                    </div>
                  </div>
                ))}
              </div>
            </div>
          )}

          {/* Privacy Cleanup & Danger Actions — Hairline-divided Section */}
          <div className="mt-5 flex flex-col justify-between gap-3 border-t border-[var(--line)] pt-4 sm:flex-row sm:items-center">
            <div className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--bad)]">
              <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
              <span>{t("隐私清理与危险操作")}</span>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={purging}
                onClick={() => purgeTasks(false)}
                className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                {t("立即清理过期记录")}
              </button>
              <button
                type="button"
                disabled={purging}
                onClick={() => purgeTasks(true)}
                className="btn-danger inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold"
              >
                <Trash2 className="h-3.5 w-3.5" />
                {t("立即清空全部测试记录")}
              </button>
            </div>
          </div>
        </Card>
      </div>
    </div>
  );
}
