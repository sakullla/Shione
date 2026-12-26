import React from "react";
import { t } from "@/i18n";
import type { SpeedLimits } from "@/types/api";

export const EMPTY_SPEED_LIMITS: SpeedLimits = {
  default_download_seconds: 0,
  max_download_seconds: 0,
  default_upload_seconds: 0,
  max_upload_seconds: 0,
  default_download_threads: 0,
  max_download_threads: 0,
  default_upload_threads: 0,
  max_upload_threads: 0,
};

export function normalizeSpeedLimits(raw?: Partial<SpeedLimits> | null): SpeedLimits {
  return {
    default_download_seconds: Math.max(0, Number(raw?.default_download_seconds) || 0),
    max_download_seconds: Math.max(0, Number(raw?.max_download_seconds) || 0),
    default_upload_seconds: Math.max(0, Number(raw?.default_upload_seconds) || 0),
    max_upload_seconds: Math.max(0, Number(raw?.max_upload_seconds) || 0),
    default_download_threads: Math.max(0, Number(raw?.default_download_threads) || 0),
    max_download_threads: Math.max(0, Number(raw?.max_download_threads) || 0),
    default_upload_threads: Math.max(0, Number(raw?.default_upload_threads) || 0),
    max_upload_threads: Math.max(0, Number(raw?.max_upload_threads) || 0),
  };
}

export function SpeedLimitsFields({
  value,
  onChange,
  title,
  subtitle,
  globalReference,
  showThreadPresets = false,
}: {
  value: SpeedLimits;
  onChange: (next: SpeedLimits) => void;
  title?: React.ReactNode;
  subtitle?: React.ReactNode;
  globalReference?: SpeedLimits | null;
  showThreadPresets?: boolean;
}) {
  const setField = (key: keyof SpeedLimits, raw: string) => {
    const n = Math.max(0, Number(raw) || 0);
    onChange({ ...value, [key]: n });
  };

  return (
    <div className="space-y-3">
      {(title || subtitle || globalReference) && (
        <div className="space-y-0.5">
          {title && (
            <div className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
              {title}
            </div>
          )}
          {subtitle && (
            <p className="text-[11px] leading-relaxed text-[var(--muted)]">
              {subtitle}
            </p>
          )}
          {globalReference && (
            <p className="text-[11px] tabular-nums text-[var(--muted)]">
              {t(
                "当前全局参考：下载 {0}s/{1}T（上限 {2}s/{3}T）· 上传 {4}s/{5}T（上限 {6}s/{7}T）",
                globalReference.default_download_seconds || 15,
                globalReference.default_download_threads || 1,
                globalReference.max_download_seconds || "∞",
                globalReference.max_download_threads || "∞",
                globalReference.default_upload_seconds || 15,
                globalReference.default_upload_threads || 1,
                globalReference.max_upload_seconds || "∞",
                globalReference.max_upload_threads || "∞"
              )}
            </p>
          )}
        </div>
      )}

      <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("默认下载时长(秒)")}</span>
          <input
            type="number"
            min={0}
            value={value.default_download_seconds || 0}
            onChange={(e) => setField("default_download_seconds", e.target.value)}
            className="field-input tabular-nums"
          />
        </label>
        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("最大下载时长(秒)")}</span>
          <input
            type="number"
            min={0}
            value={value.max_download_seconds || 0}
            onChange={(e) => setField("max_download_seconds", e.target.value)}
            className="field-input tabular-nums"
          />
        </label>
        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("默认上传时长(秒)")}</span>
          <input
            type="number"
            min={0}
            value={value.default_upload_seconds || 0}
            onChange={(e) => setField("default_upload_seconds", e.target.value)}
            className="field-input tabular-nums"
          />
        </label>
        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("最大上传时长(秒)")}</span>
          <input
            type="number"
            min={0}
            value={value.max_upload_seconds || 0}
            onChange={(e) => setField("max_upload_seconds", e.target.value)}
            className="field-input tabular-nums"
          />
        </label>

        <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
          <label className="block space-y-1">
            <span>{t("默认下载线程")}</span>
            <input
              type="number"
              min={0}
              max={32}
              value={value.default_download_threads || 0}
              onChange={(e) => setField("default_download_threads", e.target.value)}
              className="field-input tabular-nums"
            />
          </label>
          {showThreadPresets && (
            <div className="flex flex-wrap gap-1 pt-0.5">
              {[1, 4, 8].map((n) => (
                <button
                  key={n}
                  type="button"
                  onClick={() =>
                    onChange({ ...value, default_download_threads: n })
                  }
                  className={`rounded-md border px-2 py-0.5 text-[11px] font-medium tabular-nums transition-colors ${
                    value.default_download_threads === n
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] text-[var(--muted)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                  }`}
                >
                  {n}T
                </button>
              ))}
            </div>
          )}
        </div>
        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("最大下载线程")}</span>
          <input
            type="number"
            min={0}
            max={32}
            value={value.max_download_threads || 0}
            onChange={(e) => setField("max_download_threads", e.target.value)}
            className="field-input tabular-nums"
          />
        </label>
        <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
          <label className="block space-y-1">
            <span>{t("默认上传线程")}</span>
            <input
              type="number"
              min={0}
              max={32}
              value={value.default_upload_threads || 0}
              onChange={(e) => setField("default_upload_threads", e.target.value)}
              className="field-input tabular-nums"
            />
          </label>
          {showThreadPresets && (
            <div className="flex flex-wrap gap-1 pt-0.5">
              {[1, 4, 8].map((n) => (
                <button
                  key={n}
                  type="button"
                  onClick={() =>
                    onChange({ ...value, default_upload_threads: n })
                  }
                  className={`rounded-md border px-2 py-0.5 text-[11px] font-medium tabular-nums transition-colors ${
                    value.default_upload_threads === n
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] text-[var(--muted)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                  }`}
                >
                  {n}T
                </button>
              ))}
            </div>
          )}
        </div>
        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("最大上传线程")}</span>
          <input
            type="number"
            min={0}
            max={32}
            value={value.max_upload_threads || 0}
            onChange={(e) => setField("max_upload_threads", e.target.value)}
            className="field-input tabular-nums"
          />
        </label>
      </div>
    </div>
  );
}
