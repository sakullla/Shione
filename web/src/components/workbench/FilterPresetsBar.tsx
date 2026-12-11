import React from "react";
import { Check, RotateCcw, Sparkles } from "lucide-react";
import { t } from "@/i18n";

export interface FilterPresetItem {
  id: string;
  label: string;
  mode: "include" | "exclude";
  keywords: string[];
}

export const FILTER_PRESETS: FilterPresetItem[] = [
  {
    id: "exclude-info",
    label: "排除说明/过期/官网",
    mode: "exclude",
    keywords: ["过期", "官网", "剩余流量", "套餐", "重置", "到期", "网址"],
  },
  {
    id: "exclude-maint",
    label: "排除维护/倍率/测试",
    mode: "exclude",
    keywords: ["维护", "失效", "测试", "通知", "倍率"],
  },
  {
    id: "include-hk-jp-sg-us",
    label: "仅港日新美",
    mode: "include",
    keywords: ["香港", "HK", "日本", "JP", "新加坡", "SG", "美国", "US"],
  },
  {
    id: "include-asia",
    label: "仅亚太节点",
    mode: "include",
    keywords: ["香港", "HK", "台湾", "TW", "日本", "JP", "新加坡", "SG", "韩国", "KR"],
  },
  {
    id: "include-iplc",
    label: "仅专线 / IPLC",
    mode: "include",
    keywords: ["IPLC", "IEPL", "专线", "BGP"],
  },
];

function parseTokens(raw: string): string[] {
  return raw
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function hasAllTokens(raw: string, keywords: readonly string[]): boolean {
  const existing = new Set(parseTokens(raw).map((s) => s.toLowerCase()));
  return keywords.every((k) => existing.has(k.toLowerCase()));
}

function toggleTokens(raw: string, keywords: readonly string[]): string {
  const existing = parseTokens(raw);
  const allPresent = hasAllTokens(raw, keywords);
  if (allPresent) {
    const removeSet = new Set(keywords.map((k) => k.toLowerCase()));
    return existing
      .filter((tok) => !removeSet.has(tok.toLowerCase()))
      .join(", ");
  }
  const seen = new Set(existing.map((tok) => tok.toLowerCase()));
  const next = [...existing];
  for (const k of keywords) {
    if (!seen.has(k.toLowerCase())) {
      next.push(k);
      seen.add(k.toLowerCase());
    }
  }
  return next.join(", ");
}

export function FilterPresetsBar({
  includeText,
  excludeText,
  onChangeInclude,
  onChangeExclude,
  onResetFilters,
  hasActiveFilters = false,
}: {
  includeText: string;
  excludeText: string;
  onChangeInclude: (next: string) => void;
  onChangeExclude: (next: string) => void;
  onResetFilters?: () => void;
  hasActiveFilters?: boolean;
}) {
  return (
    <div className="rounded-2xl border border-[var(--line)] bg-[var(--surface-2)]/40 p-3.5">
      <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--ink-2)]">
          <Sparkles className="h-3.5 w-3.5 text-[var(--brand)]" />
          {t("快捷筛选预设")}
        </span>
        {hasActiveFilters && onResetFilters && (
          <button
            type="button"
            onClick={onResetFilters}
            className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-[var(--muted)] transition-colors hover:bg-[var(--surface)] hover:text-[var(--bad)]"
          >
            <RotateCcw className="h-3 w-3" />
            {t("清空筛选")}
          </button>
        )}
      </div>

      <div className="flex flex-wrap gap-1.5">
        {FILTER_PRESETS.map((preset) => {
          const targetRaw =
            preset.mode === "include" ? includeText : excludeText;
          const active = hasAllTokens(targetRaw, preset.keywords);
          return (
            <button
              key={preset.id}
              type="button"
              aria-pressed={active}
              onClick={() => {
                if (preset.mode === "include") {
                  onChangeInclude(toggleTokens(includeText, preset.keywords));
                } else {
                  onChangeExclude(toggleTokens(excludeText, preset.keywords));
                }
              }}
              className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-all ${
                active
                  ? preset.mode === "exclude"
                    ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)] shadow-[var(--shadow-xs)]"
                    : "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] shadow-[var(--shadow-xs)]"
                  : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:bg-[var(--surface-2)]"
              }`}
            >
              {active && <Check className="h-3 w-3 shrink-0" />}
              <span>{t(preset.label)}</span>
            </button>
          );
        })}
      </div>
    </div>
  );
}
