import React from "react";
import { Check } from "lucide-react";
import { t } from "@/i18n";
import type { ReportTheme } from "@/types/api";

export interface ReportThemeOption {
  id: ReportTheme;
  label: string;
  desc: string;
  canvas: string;
  surface: string;
  border: string;
  ribbonFrom: string;
  ribbonTo: string;
  ink: string;
  muted: string;
  accent: string;
  ok: string;
}

export const REPORT_THEMES: ReportThemeOption[] = [
  {
    id: "light",
    label: "晨雾白",
    desc: "清透高对比",
    canvas: "#f6f7f9",
    surface: "#ffffff",
    border: "#dde2ec",
    ribbonFrom: "#2563eb",
    ribbonTo: "#0ea5e9",
    ink: "#0f172a",
    muted: "#526075",
    accent: "#2563eb",
    ok: "#0e7454",
  },
  {
    id: "dark",
    label: "暗夜深蓝",
    desc: "护眼深邃感",
    canvas: "#090b0f",
    surface: "#10131a",
    border: "#2a3142",
    ribbonFrom: "#38bdf8",
    ribbonTo: "#818cf8",
    ink: "#f4f6fa",
    muted: "#9ba5b8",
    accent: "#38bdf8",
    ok: "#34d399",
  },
  {
    id: "ocean",
    label: "潮汐青",
    desc: "深海青墨质感",
    canvas: "#051118",
    surface: "#0a1b25",
    border: "#1d4256",
    ribbonFrom: "#2dd4bf",
    ribbonTo: "#22d3ee",
    ink: "#f0fdfe",
    muted: "#97c6d9",
    accent: "#2dd4bf",
    ok: "#34d399",
  },
  {
    id: "paper",
    label: "暖纸白",
    desc: "暖调杂志排版",
    canvas: "#f3efe7",
    surface: "#fffdf9",
    border: "#dfd7c8",
    ribbonFrom: "#0f6b6b",
    ribbonTo: "#1d6b85",
    ink: "#1c1916",
    muted: "#544c42",
    accent: "#0f6b6b",
    ok: "#15803d",
  },
];

export function normalizeReportTheme(value?: string): ReportTheme {
  switch ((value || "").toLowerCase().trim()) {
    case "dark":
      return "dark";
    case "ocean":
      return "ocean";
    case "paper":
      return "paper";
    default:
      return "light";
  }
}

export function ReportThemePicker({
  value,
  onChange,
  ariaLabel,
  compact = false,
  className = "",
}: {
  value?: string;
  onChange: (theme: ReportTheme) => void;
  ariaLabel?: string;
  compact?: boolean;
  className?: string;
}) {
  const current = normalizeReportTheme(value);

  return (
    <div
      role="radiogroup"
      aria-label={ariaLabel || t("报告主题")}
      className={`grid ${
        compact ? "grid-cols-2 gap-2 sm:grid-cols-4" : "grid-cols-2 gap-2.5"
      } ${className}`}
    >
      {REPORT_THEMES.map((item) => {
        const selected = current === item.id;
        return (
          <button
            key={item.id}
            type="button"
            role="radio"
            aria-checked={selected}
            onClick={() => onChange(item.id)}
            className={`group relative flex flex-col overflow-hidden rounded-lg p-1.5 text-left transition-all ${
              selected
                ? "bg-[var(--brand-soft)]/55 ring-2 ring-[var(--brand)] ring-offset-1 ring-offset-[var(--surface)]"
                : "bg-[var(--surface-2)]/35 ring-1 ring-[var(--line)] hover:bg-[var(--surface-2)]/70 hover:ring-[var(--line-strong)]"
            }`}
          >
            {/* Calm miniature report swatch */}
            <div
              className="relative w-full overflow-hidden rounded-md ring-1 ring-inset ring-black/8 dark:ring-white/10"
              style={{
                backgroundColor: item.canvas,
                height: compact ? "34px" : "44px",
              }}
            >
              <div
                className="flex items-center justify-between gap-1 px-1.5 py-1"
                style={{
                  backgroundColor: item.surface,
                  borderBottom: `1px solid ${item.border}`,
                }}
              >
                <div className="flex items-center gap-1">
                  <span
                    className="h-2 w-[2px] shrink-0 rounded-full"
                    style={{
                      background: `linear-gradient(180deg, ${item.ribbonFrom}, ${item.ribbonTo})`,
                    }}
                  />
                  <span
                    className="h-1 w-8 rounded-full opacity-85"
                    style={{ backgroundColor: item.ink }}
                  />
                </div>
                <span
                  className="h-1 w-3.5 rounded-full opacity-85"
                  style={{ backgroundColor: item.ok }}
                />
              </div>
              <div className="px-1.5 py-1">
                <div
                  className="flex items-center justify-between gap-1 rounded px-1.5 py-1"
                  style={{
                    backgroundColor: item.surface,
                  }}
                >
                  <span
                    className="h-1 w-7 rounded-full opacity-50"
                    style={{ backgroundColor: item.muted }}
                  />
                  <span className="flex items-center gap-0.5">
                    <span
                      className="h-1 w-2.5 rounded-full opacity-75"
                      style={{ backgroundColor: item.ok }}
                    />
                    <span
                      className="h-1 w-3.5 rounded-full opacity-90"
                      style={{ backgroundColor: item.accent }}
                    />
                  </span>
                </div>
              </div>
              {selected && (
                <span className="absolute right-1 top-1 flex h-3.5 w-3.5 items-center justify-center rounded-full bg-[var(--brand)] text-[var(--brand-on)]">
                  <Check className="h-2.5 w-2.5 stroke-[3]" />
                </span>
              )}
            </div>

            <div className="mt-1.5 flex items-center justify-between gap-1 px-0.5">
              <div className="min-w-0">
                <div
                  className={`truncate text-xs font-medium ${
                    selected
                      ? "font-semibold text-[var(--brand-ink)]"
                      : "text-[var(--ink)]"
                  }`}
                >
                  {t(item.label)}
                </div>
                {!compact && (
                  <div className="truncate text-[11px] text-[var(--muted)]">
                    {t(item.desc)}
                  </div>
                )}
              </div>
            </div>
          </button>
        );
      })}
    </div>
  );
}
