import React, { useEffect } from "react";
import {
  AlertCircle,
  AlertTriangle,
  ArrowLeft,
  CheckCircle2,
  Info,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { GiB, MiB, type Tone } from "@/lib/format";
import type { GroupLimits } from "@/types/api";

const BADGE_CLASSES: Record<Tone | "brand", string> = {
  ok: "bg-[var(--ok-soft)] text-[var(--ok)] border-[var(--ok-line)]",
  warn: "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn-line)]",
  bad: "bg-[var(--bad-soft)] text-[var(--bad)] border-[var(--bad-line)]",
  info: "bg-[var(--info-soft)] text-[var(--info)] border-[var(--info-line)]",
  brand: "bg-[var(--brand-soft)] text-[var(--brand-ink)] border-[var(--brand-line)]",
  neutral: "bg-[var(--surface-2)] text-[var(--ink-2)] border-[var(--line)]",
};

export function Badge({
  children,
  tone = "neutral",
  className = "",
}: {
  children: React.ReactNode;
  tone?: Tone | "brand";
  className?: string;
}) {
  return (
    <span
      className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs font-medium leading-tight ${BADGE_CLASSES[tone]} ${className}`}
    >
      {children}
    </span>
  );
}

export function Card({
  title,
  subtitle,
  actions,
  children,
  className = "",
  noPadding = false,
}: {
  title?: React.ReactNode;
  subtitle?: React.ReactNode;
  actions?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
  noPadding?: boolean;
}) {
  return (
    <section
      className={`card-surface rounded-2xl ${noPadding ? "" : "p-5"} ${className}`}
    >
      {(title || actions) && (
        <div
          className={`flex flex-wrap items-start justify-between gap-3 ${
            noPadding ? "border-b border-[var(--line)] px-5 py-4" : "mb-4"
          }`}
        >
          <div className="min-w-0">
            {title && (
              <h2 className="text-base font-semibold tracking-tight text-[var(--ink)]">
                {title}
              </h2>
            )}
            {subtitle && (
              <p className="mt-0.5 text-xs leading-relaxed text-[var(--muted)]">
                {subtitle}
              </p>
            )}
          </div>
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
      )}
      {children}
    </section>
  );
}

export function PageHeader({
  title,
  subtitle,
  backHref,
  backLabel,
  actions,
}: {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  backHref?: string;
  backLabel?: string;
  actions?: React.ReactNode;
}) {
  return (
    <div className="mb-5 flex flex-wrap items-start justify-between gap-3">
      <div className="min-w-0">
        {backHref && backLabel && (
          <a
            href={backHref}
            className="mb-1.5 inline-flex items-center gap-1 text-xs font-medium text-[var(--muted)] transition-colors hover:text-[var(--brand-ink)]"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            {backLabel}
          </a>
        )}
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ink)] sm:text-2xl">
          {title}
        </h1>
        {subtitle && (
          <p className="mt-1 text-sm text-[var(--muted)]">{subtitle}</p>
        )}
      </div>
      {actions && (
        <div className="flex flex-wrap items-center gap-2">{actions}</div>
      )}
    </div>
  );
}

export function AlertBanner({
  tone = "info",
  title,
  children,
  actions,
  className = "",
}: {
  tone?: "ok" | "warn" | "bad" | "info";
  title?: React.ReactNode;
  children?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  const styles: Record<string, string> = {
    ok: "bg-[var(--ok-soft)] border-[var(--ok-line)] text-[var(--ink)]",
    warn: "bg-[var(--warn-soft)] border-[var(--warn-line)] text-[var(--ink)]",
    bad: "bg-[var(--bad-soft)] border-[var(--bad-line)] text-[var(--ink)]",
    info: "bg-[var(--info-soft)] border-[var(--info-line)] text-[var(--ink)]",
  };
  const icon =
    tone === "ok" ? (
      <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--ok)]" />
    ) : tone === "warn" ? (
      <AlertTriangle className="h-4 w-4 shrink-0 text-[var(--warn)]" />
    ) : tone === "bad" ? (
      <AlertCircle className="h-4 w-4 shrink-0 text-[var(--bad)]" />
    ) : (
      <Info className="h-4 w-4 shrink-0 text-[var(--info)]" />
    );

  return (
    <div
      role={tone === "bad" ? "alert" : "status"}
      className={`flex flex-wrap items-start justify-between gap-3 rounded-xl border px-3.5 py-3 text-sm ${styles[tone]} ${className}`}
    >
      <div className="flex min-w-0 flex-1 items-start gap-2.5">
        <span className="mt-0.5">{icon}</span>
        <div className="min-w-0 flex-1 space-y-1">
          {title && <div className="font-medium">{title}</div>}
          {children && (
            <div className="text-xs leading-relaxed text-[var(--ink-2)]">
              {children}
            </div>
          )}
        </div>
      </div>
      {actions && <div className="flex items-center gap-2">{actions}</div>}
    </div>
  );
}

export function Toggle({
  checked,
  onChange,
  label,
  description,
  disabled = false,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  label?: string;
  description?: string;
  disabled?: boolean;
}) {
  return (
    <label
      className={`inline-flex cursor-pointer items-start gap-3 select-none ${
        disabled ? "cursor-not-allowed opacity-50" : ""
      }`}
    >
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => !disabled && onChange(!checked)}
        className={`relative mt-0.5 inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors ${
          checked
            ? "border-transparent bg-[var(--brand)]"
            : "border-[var(--line-strong)] bg-[var(--surface-3)]"
        }`}
      >
        <span
          className={`inline-block h-3.5 w-3.5 rounded-full bg-white shadow-xs transition-transform ${
            checked ? "translate-x-4" : "translate-x-0.5"
          }`}
        />
      </button>
      {(label || description) && (
        <span className="min-w-0">
          {label && (
            <span className="block text-sm font-medium text-[var(--ink)]">
              {label}
            </span>
          )}
          {description && (
            <span className="mt-0.5 block text-xs leading-relaxed text-[var(--muted)]">
              {description}
            </span>
          )}
        </span>
      )}
    </label>
  );
}

export function Modal({
  open,
  onClose,
  title,
  subtitle,
  children,
  footer,
  size = "lg",
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  subtitle?: string;
  children: React.ReactNode;
  footer?: React.ReactNode;
  size?: "sm" | "md" | "lg" | "xl";
}) {
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener("keydown", onKey);
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = "";
    };
  }, [open, onClose]);

  if (!open) return null;

  const widthClass = {
    sm: "max-w-md",
    md: "max-w-xl",
    lg: "max-w-2xl",
    xl: "max-w-4xl",
  }[size];

  return (
    <div
      className="fixed inset-0 z-[70] flex items-center justify-center bg-black/50 p-3 backdrop-blur-[2px] sm:p-5"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className={`flex max-h-[90vh] w-full flex-col overflow-hidden rounded-2xl border border-[var(--line)] bg-[var(--surface)] shadow-[var(--shadow-lg)] ${widthClass}`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex shrink-0 items-start justify-between gap-3 border-b border-[var(--line)] px-5 py-4">
          <div className="min-w-0">
            <h2 className="text-base font-semibold text-[var(--ink)]">{title}</h2>
            {subtitle && (
              <p className="mt-0.5 text-xs text-[var(--muted)]">{subtitle}</p>
            )}
          </div>
          <button
            type="button"
            aria-label={t("关闭窗口")}
            onClick={onClose}
            className="rounded-lg p-1.5 text-[var(--muted)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="flex-1 overflow-y-auto px-5 py-4">{children}</div>

        {footer && (
          <div className="flex shrink-0 flex-wrap items-center justify-end gap-2.5 border-t border-[var(--line)] bg-[var(--surface)] px-5 py-3.5">
            {footer}
          </div>
        )}
      </div>
    </div>
  );
}

export function EmptyState({
  icon,
  title,
  description,
  action,
}: {
  icon?: React.ReactNode;
  title: string;
  description?: string;
  action?: React.ReactNode;
}) {
  return (
    <div className="flex flex-col items-center justify-center rounded-2xl border border-dashed border-[var(--line-strong)] bg-[var(--surface)] px-6 py-12 text-center">
      {icon && (
        <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-2xl bg-[var(--surface-2)] text-[var(--muted)]">
          {icon}
        </div>
      )}
      <h3 className="text-sm font-semibold text-[var(--ink)]">{title}</h3>
      {description && (
        <p className="mt-1 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
          {description}
        </p>
      )}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

export function Skeleton({ kind = "list" }: { kind?: "list" | "report" | "form" }) {
  return (
    <div className="space-y-4" aria-hidden="true">
      <div className="skeleton-box h-7 w-48 rounded-lg" />
      {kind === "report" && (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          {[0, 1, 2, 3].map((i) => (
            <div key={i} className="skeleton-box h-20 rounded-2xl" />
          ))}
        </div>
      )}
      <div className="skeleton-box h-56 rounded-2xl" />
      <div className="skeleton-box h-32 rounded-2xl" />
    </div>
  );
}

export function LimitsEditor({
  value,
  onChange,
}: {
  value: GroupLimits;
  onChange: (next: GroupLimits) => void;
}) {
  const initialUnit =
    (value.download_bytes > 0 && value.download_bytes % GiB === 0) ||
    (value.upload_bytes > 0 && value.upload_bytes % GiB === 0) ||
    (value.download_bytes <= 0 && value.upload_bytes <= 0)
      ? GiB
      : MiB;
  const [unit, setUnit] = React.useState<number>(initialUnit);

  const tasksUnlimited = value.tasks < 0;
  const dlUnlimited = value.download_bytes < 0;
  const ulUnlimited = value.upload_bytes < 0;

  const toUnitStr = (bytes: number) => {
    if (bytes < 0) return "";
    if (bytes === 0) return "0";
    return String(Number((bytes / unit).toPrecision(8)));
  };

  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <div className="space-y-1">
        <div className="flex items-center justify-between text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月任务数")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              checked={tasksUnlimited}
              onChange={(e) =>
                onChange({ ...value, tasks: e.target.checked ? -1 : 100 })
              }
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="number"
          min={0}
          step={1}
          disabled={tasksUnlimited}
          placeholder={tasksUnlimited ? t("不限") : "0"}
          value={tasksUnlimited ? "" : value.tasks}
          onChange={(e) =>
            onChange({
              ...value,
              tasks: Math.max(0, Math.floor(Number(e.target.value) || 0)),
            })
          }
          className="field-input tabular-nums"
        />
      </div>

      <div className="space-y-1">
        <span className="block text-xs font-medium text-[var(--ink-2)]">
          {t("流量单位")}
        </span>
        <select
          value={unit}
          onChange={(e) => setUnit(Number(e.target.value))}
          className="field-input"
        >
          <option value={GiB}>GiB</option>
          <option value={MiB}>MiB</option>
          <option value={1}>{t("字节 (B)")}</option>
        </select>
      </div>

      <div className="space-y-1">
        <div className="flex items-center justify-between text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月下载额度")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              checked={dlUnlimited}
              onChange={(e) =>
                onChange({
                  ...value,
                  download_bytes: e.target.checked ? -1 : 10 * GiB,
                })
              }
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="number"
          min={0}
          step="any"
          disabled={dlUnlimited}
          placeholder={dlUnlimited ? t("不限") : "0"}
          value={toUnitStr(value.download_bytes)}
          onChange={(e) =>
            onChange({
              ...value,
              download_bytes: Math.max(
                0,
                Math.round((Number(e.target.value) || 0) * unit)
              ),
            })
          }
          className="field-input tabular-nums"
        />
      </div>

      <div className="space-y-1">
        <div className="flex items-center justify-between text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月上传额度")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              checked={ulUnlimited}
              onChange={(e) =>
                onChange({
                  ...value,
                  upload_bytes: e.target.checked ? -1 : 10 * GiB,
                })
              }
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="number"
          min={0}
          step="any"
          disabled={ulUnlimited}
          placeholder={ulUnlimited ? t("不限") : "0"}
          value={toUnitStr(value.upload_bytes)}
          onChange={(e) =>
            onChange({
              ...value,
              upload_bytes: Math.max(
                0,
                Math.round((Number(e.target.value) || 0) * unit)
              ),
            })
          }
          className="field-input tabular-nums"
        />
      </div>
    </div>
  );
}
