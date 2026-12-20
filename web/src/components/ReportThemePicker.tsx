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
    canvas: "#f7f8fa",
    surface: "#ffffff",
    border: "#e1e5ec",
    ribbonFrom: "#0f628b",
    ribbonTo: "#1d6fa5",
    ink: "#111318",
    muted: "#566070",
    accent: "#0f628b",
    ok: "#0e7454",
  },
  {
    id: "dark",
    label: "暗夜深蓝",
    desc: "护眼深邃感",
    canvas: "#0b0c0e",
    surface: "#111317",
    border: "#2a303d",
    ribbonFrom: "#38bdf8",
    ribbonTo: "#2dd4bf",
    ink: "#f3f4f6",
    muted: "#9aa3b2",
    accent: "#38bdf8",
    ok: "#34d399",
  },
  {
    id: "ocean",
    label: "潮汐青",
    desc: "深海青墨质感",
    canvas: "#06131a",
    surface: "#0b1d27",
    border: "#1c4053",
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
    canvas: "#f4f0e8",
    surface: "#fffdf9",
    border: "#e2dacd",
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
        compact ? "grid-cols-2 gap-2.5 sm:grid-cols-4" : "grid-cols-2 gap-2.5"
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
            className={`group relative flex flex-col overflow-hidden rounded-xl border p-2 text-left transition-colors ${
              selected
                ? "border-[var(--brand)] bg-[var(--brand-soft)] shadow-[var(--shadow-xs)] ring-1 ring-inset ring-[var(--brand-line)]"
                : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)] hover:bg-[var(--surface-2)]/60"
            }`}
          >
            {/* Miniature precision report swatch */}
            <div
              className="relative w-full overflow-hidden rounded-lg border"
              style={{
                backgroundColor: item.canvas,
                borderColor: item.border,
                height: compact ? "38px" : "48px",
              }}
            >
              <div
                className="flex items-center justify-between gap-1 border-b px-1.5 py-1"
                style={{
                  backgroundColor: item.surface,
                  borderColor: item.border,
                }}
              >
                <div className="flex items-center gap-1">
                  <span
                    className="h-2.5 w-[2.5px] shrink-0 rounded-full"
                    style={{ backgroundColor: item.accent }}
                  />
                  <span
                    className="h-1.5 w-9 rounded-full opacity-85"
                    style={{ backgroundColor: item.ink }}
                  />
                </div>
                <span
                  className="h-1.5 w-3.5 rounded-full"
                  style={{ backgroundColor: item.ok }}
                />
              </div>
              <div className="px-1.5 py-1">
                <div
                  className="flex items-center justify-between gap-1 rounded-md border px-1.5 py-1"
                  style={{
                    backgroundColor: item.surface,
                    borderColor: item.border,
                  }}
                >
                  <span
                    className="h-1 w-7 rounded-full opacity-55"
                    style={{ backgroundColor: item.muted }}
                  />
                  <span
                    className="h-1 w-6 rounded-full"
                    style={{ backgroundColor: item.accent }}
                  />
                </div>
              </div>
              {selected && (
                <span className="absolute right-1.5 top-1.5 flex h-4 w-4 items-center justify-center rounded-full bg-[var(--brand)] text-[var(--brand-on)] shadow-sm">
                  <Check className="h-2.5 w-2.5 stroke-[3]" />
                </span>
              )}
            </div>

            <div className="mt-2 flex items-center justify-between gap-1 px-0.5">
              <div className="min-w-0">
                <div
                  className={`truncate text-xs font-semibold ${
                    selected ? "text-[var(--brand-ink)]" : "text-[var(--ink)]"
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
