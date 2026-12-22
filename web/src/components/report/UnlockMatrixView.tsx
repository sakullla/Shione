import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Check,
  ChevronDown,
  ChevronRight,
  Filter,
  Globe,
  Layers,
  Loader2,
  RotateCcw,
  Sparkles,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { FlagSprite, FlagText } from "@/components/FlagText";
import { PagedList } from "@/components/PagedList";
import { Badge, Card, SearchInput, Select, Toggle } from "@/components/ui";
import {
  DEFAULT_DARK_COLOR_SCALES,
  DEFAULT_LIGHT_COLOR_SCALES,
  getRateTone,
  type ResolvedColorScales,
} from "@/lib/colorScales";
import { parseFlagCode } from "@/lib/flags";
import { readableReason } from "@/lib/format";
import type { NormalizedReportRow } from "@/lib/reportMetrics";
import type { Measurement, NetworkInfo, TaskResult } from "@/types/api";
import { getRowExitRegion } from "./ReportInsightsPanel";

export function extractUnlockServiceItems(
  result: TaskResult | null | undefined
): string[] {
  if (!result) return [];
  const offeredMap = new Map<string, { category?: string; kind?: string }>();
  for (const it of result.selection?.offered || []) {
    offeredMap.set(it.id, { category: it.category, kind: it.kind });
  }
  const measurementKindMap = new Map<string, string>();
  for (const m of result.measurements || []) {
    if (m.kind && !measurementKindMap.has(m.item_id)) {
      measurementKindMap.set(m.item_id, m.kind);
    }
  }
  const out: string[] = [];
  for (const id of result.selected_items || []) {
    const off = offeredMap.get(id);
    if (
      id.startsWith("service.") ||
      off?.category === "service" ||
      off?.kind === "service" ||
      measurementKindMap.get(id) === "service"
    ) {
      out.push(id);
    }
  }
  return out;
}

export interface UnlockMatrixViewProps {
  result: TaskResult;
  rows: NormalizedReportRow<Measurement, NetworkInfo>[];
  itemLabels: Map<string, string>;
  lang?: string;
  colorScales?: ResolvedColorScales;
  onSelectNode: (nodeId: string) => void;
  listKey?: string;
}

function MatrixCell({
  measurement,
  queued,
  inProgress,
  serviceLabel,
  colorScales,
}: {
  measurement?: Measurement;
  queued: boolean;
  inProgress: boolean;
  serviceLabel: string;
  colorScales: ResolvedColorScales;
}) {
  const chrome = colorScales.chrome;

  if (!measurement) {
    if (queued || inProgress) {
      return (
        <span
          title={`${serviceLabel} · ${queued ? t("排队中") : t("检测中")}`}
          className="inline-flex h-6 min-w-[44px] items-center justify-center rounded-md border border-[var(--info-line)] bg-[var(--info-soft)] px-1.5 text-[10.5px] text-[var(--info)]"
        >
          {inProgress ? (
            <Loader2 className="h-3 w-3 animate-spin" />
          ) : (
            <span>…</span>
          )}
        </span>
      );
    }
    return (
      <span className="inline-flex h-6 min-w-[44px] items-center justify-center text-[11px] text-[var(--muted)]">
        —
      </span>
    );
  }

  const region = (measurement.service_region || "").trim();
  const flagCode = parseFlagCode(region);
  const reason = readableReason(measurement);
  const isDns =
    measurement.status === "success" &&
    measurement.unlock_relation === "cross_region";

  if (measurement.status === "success") {
    const bg = isDns ? chrome.dnsBg : chrome.okBg;
    const border = isDns ? chrome.dnsBorder : chrome.okBorder;
    const fg = isDns ? chrome.dnsFg : chrome.okFg;
    const title = [
      serviceLabel,
      isDns ? t("DNS 跨区解锁") : t("完整解锁"),
      region,
      reason,
    ]
      .filter(Boolean)
      .join(" · ");

    return (
      <span
        title={title}
        className="inline-flex h-6 min-w-[52px] max-w-[96px] items-center justify-center gap-1 rounded-md border px-1.5 text-[11px] font-semibold leading-none tabular-nums"
        style={{ backgroundColor: bg, borderColor: border, color: fg }}
      >
        {flagCode ? (
          <FlagSprite code={flagCode} size="xs" />
        ) : (
          !region && <Check className="h-3 w-3 shrink-0" />
        )}
        {region && <span className="truncate">{region}</span>}
        {isDns && (
          <span className="rounded bg-black/10 px-1 py-px font-mono text-[9px] font-bold leading-none dark:bg-white/10">
            DNS
          </span>
        )}
      </span>
    );
  }

  if (measurement.status === "partial") {
    const label = measurement.partial_label || t("自制");
    const title = [serviceLabel, label, region, reason].filter(Boolean).join(" · ");
    return (
      <span
        title={title}
        className="inline-flex h-6 min-w-[52px] max-w-[96px] items-center justify-center gap-1 rounded-md border px-1.5 text-[10.5px] font-semibold leading-none"
        style={{
          backgroundColor: chrome.warnBg,
          borderColor: chrome.warnBorder,
          color: chrome.warnFg,
        }}
      >
        <span className="truncate">{region ? `${label}·${region}` : label}</span>
      </span>
    );
  }

  if (measurement.status === "restricted") {
    const title = [serviceLabel, t("区域受限"), region, reason]
      .filter(Boolean)
      .join(" · ");
    return (
      <span
        title={title}
        className="inline-flex h-6 min-w-[52px] items-center justify-center rounded-md border px-1.5 text-[10.5px] font-medium leading-none"
        style={{
          backgroundColor: chrome.restrictedBg,
          borderColor: chrome.restrictedBorder,
          color: chrome.restrictedFg,
        }}
      >
        {t("受限")}
      </span>
    );
  }

  if (measurement.status === "timeout" || measurement.status === "failed") {
    const text = measurement.status === "timeout" ? t("超时") : t("失败");
    const title = [serviceLabel, text, reason].filter(Boolean).join(" · ");
    return (
      <span
        title={title}
        className="inline-flex h-6 min-w-[52px] items-center justify-center rounded-md border px-1.5 text-[10.5px] font-medium leading-none"
        style={{
          backgroundColor: chrome.badBg,
          borderColor: chrome.badBorder,
          color: chrome.badFg,
        }}
      >
        {text}
      </span>
    );
  }

  if (measurement.status === "unknown") {
    const label = t("未知");
    const title = [serviceLabel, label, region, reason].filter(Boolean).join(" · ");
    return (
      <span
        title={title}
        className="inline-flex h-6 min-w-[52px] items-center justify-center rounded-md border border-[var(--line-strong)] bg-[var(--surface-2)] px-1.5 text-[10.5px] font-medium leading-none text-[var(--ink-2)]"
      >
        {label}
      </span>
    );
  }

  return (
    <span
      title={[serviceLabel, reason].filter(Boolean).join(" · ") || undefined}
      className="inline-flex h-6 min-w-[44px] items-center justify-center rounded-md border border-[var(--line)] bg-[var(--surface-2)]/60 px-1.5 text-[10.5px] text-[var(--muted)]"
    >
      —
    </span>
  );
}

export function UnlockMatrixView({
  result,
  rows,
  itemLabels,
  lang = "zh",
  colorScales,
  onSelectNode,
  listKey = "matrix",
}: UnlockMatrixViewProps) {
  const effectiveScales =
    colorScales ||
    (typeof document !== "undefined" &&
    document.documentElement.getAttribute("data-theme") === "dark"
      ? DEFAULT_DARK_COLOR_SCALES
      : DEFAULT_LIGHT_COLOR_SCALES);

  const serviceItems = useMemo(
    () => extractUnlockServiceItems(result),
    [result]
  );

  const [search, setSearch] = useState("");
  const [regionFilter, setRegionFilter] = useState<string>("all");
  const [groupByRegion, setGroupByRegion] = useState(false);
  const [fullUnlockOnly, setFullUnlockOnly] = useState(false);
  const [requiredServices, setRequiredServices] = useState<string[]>([]);
  const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>(
    {}
  );

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const [canScrollRight, setCanScrollRight] = useState(false);

  const checkScroll = useCallback(() => {
    const el = scrollerRef.current;
    if (!el) return;
    const overflow = el.scrollWidth - el.clientWidth;
    setCanScrollRight(overflow > 6 && el.scrollLeft < overflow - 4);
  }, []);

  useEffect(() => {
    checkScroll();
    const el = scrollerRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => checkScroll());
    ro.observe(el);
    if (el.firstElementChild) ro.observe(el.firstElementChild);
    return () => ro.disconnect();
  }, [checkScroll, serviceItems.length]);

  const regionOptions = useMemo(() => {
    const map = new Map<string, { key: string; label: string; count: number }>();
    for (const r of rows) {
      const reg = getRowExitRegion(r, lang);
      const key = reg?.key || "__unknown__";
      const label = reg?.label || t("未解析地区");
      const cur = map.get(key);
      if (cur) cur.count++;
      else map.set(key, { key, label, count: 1 });
    }
    return Array.from(map.values()).sort(
      (a, b) =>
        (a.key === "__unknown__" ? 1 : b.key === "__unknown__" ? -1 : 0) ||
        b.count - a.count ||
        a.label.localeCompare(b.label)
    );
  }, [rows, lang]);

  const toggleRequiredService = (itemId: string) => {
    setRequiredServices((prev) =>
      prev.includes(itemId)
        ? prev.filter((x) => x !== itemId)
        : [...prev, itemId]
    );
  };

  const rowFullUnlockCount = useCallback(
    (row: NormalizedReportRow<Measurement, NetworkInfo>) => {
      let full = 0;
      for (const id of serviceItems) {
        if (row.measurements.get(id)?.status === "success") full++;
      }
      return full;
    },
    [serviceItems]
  );

  const filteredRows = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list = rows.filter((r) => {
      if (q) {
        const reg = getRowExitRegion(r, lang);
        const hay = `${r.name} ${r.protocol} ${reg?.label || ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      if (regionFilter !== "all") {
        const reg = getRowExitRegion(r, lang);
        const key = reg?.key || "__unknown__";
        if (key !== regionFilter) return false;
      }
      if (requiredServices.length > 0) {
        for (const sid of requiredServices) {
          const st = r.measurements.get(sid)?.status;
          if (fullUnlockOnly ? st !== "success" : st !== "success" && st !== "partial") {
            return false;
          }
        }
      } else if (fullUnlockOnly) {
        if (rowFullUnlockCount(r) === 0) return false;
      }
      return true;
    });

    // Sort by full unlock count desc, then total unlock count desc, then min latency asc
    return [...list].sort((a, b) => {
      const fa = rowFullUnlockCount(a);
      const fb = rowFullUnlockCount(b);
      if (fb !== fa) return fb - fa;
      if (b.unlockCount !== a.unlockCount) return b.unlockCount - a.unlockCount;
      const la = Number.isFinite(a.minLatency) ? a.minLatency : Infinity;
      const lb = Number.isFinite(b.minLatency) ? b.minLatency : Infinity;
      if (la !== lb) return la - lb;
      return a.idx - b.idx;
    });
  }, [
    rows,
    search,
    lang,
    regionFilter,
    requiredServices,
    fullUnlockOnly,
    rowFullUnlockCount,
  ]);

  const serviceStats = useMemo(() => {
    const stats = new Map<
      string,
      { full: number; partial: number; total: number; pct: number }
    >();
    for (const sid of serviceItems) {
      let full = 0;
      let partial = 0;
      let total = 0;
      for (const r of filteredRows) {
        const m = r.measurements.get(sid);
        if (!m) continue;
        total++;
        if (m.status === "success") full++;
        else if (m.status === "partial") partial++;
      }
      const pct = total > 0 ? Math.round(((full + partial) / total) * 100) : 0;
      stats.set(sid, { full, partial, total, pct });
    }
    return stats;
  }, [serviceItems, filteredRows]);

  const groupedRows = useMemo(() => {
    if (!groupByRegion) return null;
    const map = new Map<
      string,
      {
        key: string;
        label: string;
        flagCode: string | null;
        rows: NormalizedReportRow<Measurement, NetworkInfo>[];
      }
    >();
    for (const r of filteredRows) {
      const reg = getRowExitRegion(r, lang);
      const key = reg?.key || "__unknown__";
      const label = reg?.label || t("未解析地区");
      const flagCode = reg?.flagCode || null;
      const cur = map.get(key);
      if (cur) cur.rows.push(r);
      else map.set(key, { key, label, flagCode, rows: [r] });
    }
    return Array.from(map.values()).sort(
      (a, b) =>
        (a.key === "__unknown__" ? 1 : b.key === "__unknown__" ? -1 : 0) ||
        b.rows.length - a.rows.length ||
        a.label.localeCompare(b.label)
    );
  }, [groupByRegion, filteredRows, lang]);

  const hasFilters = Boolean(
    search.trim() ||
      regionFilter !== "all" ||
      fullUnlockOnly ||
      requiredServices.length > 0
  );

  if (serviceItems.length === 0) return null;

  const chrome = effectiveScales.chrome;

  const renderDesktopRow = (row: NormalizedReportRow<Measurement, NetworkInfo>) => {
    const reg = getRowExitRegion(row, lang);
    const fullCount = rowFullUnlockCount(row);
    return (
      <tr
        key={row.nodeId}
        onClick={() => onSelectNode(row.nodeId)}
        className="group cursor-pointer transition-colors hover:bg-[var(--surface-2)]/60"
      >
        <td className="sticky-col-shadow sticky left-0 z-10 max-w-[250px] border-r border-[var(--line)] bg-[var(--surface)] px-3.5 py-2 transition-colors group-hover:bg-[var(--surface-2)]">
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              onSelectNode(row.nodeId);
            }}
            className="flex w-full items-center justify-between gap-2 text-left"
          >
            <span className="flex min-w-0 items-center gap-1.5">
              <span
                className={`h-2 w-2 shrink-0 rounded-full ${
                  row.queued
                    ? "bg-[var(--muted)]/60"
                    : row.inProgress && !row.hasFailure
                      ? "bg-[var(--info)] animate-pulse"
                      : row.healthy
                        ? "bg-[var(--ok)]"
                        : "bg-[var(--bad)]"
                }`}
              />
              {reg?.flagCode && <FlagSprite code={reg.flagCode} size="xs" />}
              <span className="truncate text-xs font-medium text-[var(--ink)]">
                <FlagText text={row.name} size="xs" />
              </span>
            </span>
            <span className="shrink-0 rounded-md bg-[var(--surface-2)] px-1.5 py-px font-mono text-[10.5px] font-semibold tabular-nums text-[var(--ink-2)]">
              {fullCount}/{serviceItems.length}
            </span>
          </button>
        </td>
        {serviceItems.map((sid) => (
          <td key={sid} className="whitespace-nowrap px-2 py-1.5 text-center">
            <MatrixCell
              measurement={row.measurements.get(sid)}
              queued={row.queued}
              inProgress={row.inProgress}
              serviceLabel={itemLabels.get(sid) || sid}
              colorScales={effectiveScales}
            />
          </td>
        ))}
      </tr>
    );
  };

  const renderMobileCard = (row: NormalizedReportRow<Measurement, NetworkInfo>) => {
    const reg = getRowExitRegion(row, lang);
    const fullCount = rowFullUnlockCount(row);
    return (
      <button
        key={row.nodeId}
        type="button"
        onClick={() => onSelectNode(row.nodeId)}
        className="flex w-full flex-col gap-2 px-3.5 py-3 text-left transition-colors hover:bg-[var(--surface-2)]/45"
      >
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5">
            {reg?.flagCode && <FlagSprite code={reg.flagCode} size="xs" />}
            <span className="truncate text-xs font-semibold text-[var(--ink)]">
              <FlagText text={row.name} size="xs" />
            </span>
          </div>
          <Badge tone={fullCount > 0 ? "ok" : "neutral"} className="tabular-nums">
            {fullCount}/{serviceItems.length}
          </Badge>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {serviceItems.map((sid) => {
            const label = itemLabels.get(sid) || sid;
            const m = row.measurements.get(sid);
            return (
              <div
                key={sid}
                className="inline-flex items-center gap-1 rounded-md border border-[var(--line)] bg-[var(--surface-2)]/35 p-0.5 pl-1.5 text-[10.5px]"
              >
                <span className="max-w-[84px] truncate font-medium text-[var(--ink-2)]">
                  {label}
                </span>
                <MatrixCell
                  measurement={m}
                  queued={row.queued}
                  inProgress={row.inProgress}
                  serviceLabel={label}
                  colorScales={effectiveScales}
                />
              </div>
            );
          })}
        </div>
      </button>
    );
  };

  return (
    <Card noPadding>
      {/* Matrix Toolbar */}
      <div className="flex flex-col gap-2.5 border-b border-[var(--line)] px-4 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <SearchInput
            size="sm"
            value={search}
            onChange={setSearch}
            placeholder={t("搜索节点名、协议或地区…")}
            containerClassName="w-full sm:w-52"
          />

          {regionOptions.length > 1 && (
            <Select
              ariaLabel={t("按出口地区筛选")}
              value={regionFilter}
              onChange={setRegionFilter}
              className="w-auto min-w-[132px] py-1.5 text-xs"
              options={[
                { value: "all", label: t("全部地区") },
                ...regionOptions.map((r) => ({
                  value: r.key,
                  label: `${r.label} (${r.count})`,
                })),
              ]}
            />
          )}

          {regionOptions.length > 1 && (
            <button
              type="button"
              aria-pressed={groupByRegion}
              onClick={() => setGroupByRegion((v) => !v)}
              className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                groupByRegion
                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                  : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:text-[var(--ink)]"
              }`}
            >
              <Layers className="h-3.5 w-3.5" />
              {t("按地区分组")}
            </button>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-3">
          <Toggle
            checked={fullUnlockOnly}
            onChange={setFullUnlockOnly}
            label={t("仅看完整解锁")}
          />
          {hasFilters && (
            <button
              type="button"
              onClick={() => {
                setSearch("");
                setRegionFilter("all");
                setFullUnlockOnly(false);
                setRequiredServices([]);
              }}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
            >
              <RotateCcw className="h-3.5 w-3.5" />
              {t("重置")}
            </button>
          )}
        </div>
      </div>

      {/* Legend & Required Service Filter Pills */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-4 py-2 text-[11px]">
        <div className="flex flex-wrap items-center gap-2">
          <span className="inline-flex items-center gap-1 font-medium text-[var(--muted)]">
            <Sparkles className="h-3 w-3 text-[var(--brand)]" />
            {t("图例")}：
          </span>
          <span
            className="inline-flex items-center gap-1 rounded border px-1.5 py-px font-semibold"
            style={{
              backgroundColor: chrome.okBg,
              borderColor: chrome.okBorder,
              color: chrome.okFg,
            }}
          >
            {t("完整解锁")}
          </span>
          <span
            className="inline-flex items-center gap-1 rounded border px-1.5 py-px font-semibold"
            style={{
              backgroundColor: chrome.dnsBg,
              borderColor: chrome.dnsBorder,
              color: chrome.dnsFg,
            }}
          >
            DNS {t("解锁")}
          </span>
          <span
            className="inline-flex items-center gap-1 rounded border px-1.5 py-px font-semibold"
            style={{
              backgroundColor: chrome.warnBg,
              borderColor: chrome.warnBorder,
              color: chrome.warnFg,
            }}
          >
            {t("仅自制 / 部分")}
          </span>
          <span
            className="inline-flex items-center gap-1 rounded border px-1.5 py-px font-medium"
            style={{
              backgroundColor: chrome.restrictedBg,
              borderColor: chrome.restrictedBorder,
              color: chrome.restrictedFg,
            }}
          >
            {t("区域受限")}
          </span>
          <span
            className="inline-flex items-center gap-1 rounded border px-1.5 py-px font-medium"
            style={{
              backgroundColor: chrome.badBg,
              borderColor: chrome.badBorder,
              color: chrome.badFg,
            }}
          >
            {t("失败 / 超时")}
          </span>
        </div>

        {requiredServices.length > 0 ? (
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="inline-flex items-center gap-1 text-[var(--muted)]">
              <Filter className="h-3 w-3" />
              {t("必解锁")}：
            </span>
            {requiredServices.map((sid) => (
              <button
                key={sid}
                type="button"
                onClick={() => toggleRequiredService(sid)}
                className="inline-flex items-center gap-1 rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)] px-1.5 py-0.5 text-[11px] font-semibold text-[var(--brand-ink)]"
              >
                <span>{itemLabels.get(sid) || sid}</span>
                <X className="h-2.5 w-2.5" />
              </button>
            ))}
          </div>
        ) : (
          <span className="text-[var(--muted)]">
            {t("点击列头可叠加筛选必解锁服务")}
          </span>
        )}
      </div>

      {/* Empty state */}
      {filteredRows.length === 0 ? (
        <div className="flex flex-col items-center justify-center gap-2.5 px-4 py-10 text-center text-xs text-[var(--muted)]">
          <span>{t("当前条件下没有匹配的解锁节点")}</span>
          {hasFilters && (
            <button
              type="button"
              onClick={() => {
                setSearch("");
                setRegionFilter("all");
                setFullUnlockOnly(false);
                setRequiredServices([]);
              }}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              <RotateCcw className="h-3.5 w-3.5" />
              {t("重置筛选")}
            </button>
          )}
        </div>
      ) : groupedRows ? (
        /* Grouped by Exit Region */
        <div className="divide-y divide-[var(--line)]">
          {groupedRows.map((grp) => {
            const collapsed = Boolean(collapsedGroups[grp.key]);
            return (
              <div key={grp.key}>
                <button
                  type="button"
                  aria-expanded={!collapsed}
                  onClick={() =>
                    setCollapsedGroups((prev) => ({
                      ...prev,
                      [grp.key]: !prev[grp.key],
                    }))
                  }
                  className="flex w-full items-center justify-between gap-2 bg-[var(--surface-2)]/50 px-4 py-2 text-left text-xs font-semibold text-[var(--ink)] transition-colors hover:bg-[var(--surface-2)]"
                >
                  <span className="inline-flex items-center gap-2">
                    {collapsed ? (
                      <ChevronRight className="h-3.5 w-3.5 text-[var(--muted)]" />
                    ) : (
                      <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
                    )}
                    {grp.flagCode ? (
                      <FlagSprite code={grp.flagCode} size="sm" />
                    ) : (
                      <Globe className="h-3.5 w-3.5 text-[var(--muted)]" />
                    )}
                    <span>{grp.label}</span>
                  </span>
                  <Badge tone="neutral" className="tabular-nums">
                    {grp.rows.length} {t("节点")}
                  </Badge>
                </button>
                {!collapsed && (
                  <>
                    <div className="divide-y divide-[var(--line)] md:hidden">
                      {grp.rows.map(renderMobileCard)}
                    </div>
                    <div className="hidden overflow-x-auto md:block">
                      <table className="w-full border-collapse text-left text-xs">
                        <thead>
                          <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/35 text-[11px] font-semibold text-[var(--muted)]">
                            <th className="sticky-col-shadow sticky left-0 z-10 min-w-[200px] border-r border-[var(--line)] bg-[var(--surface)] px-3.5 py-2">
                              {t("代理节点")}
                            </th>
                            {serviceItems.map((sid) => {
                              const required = requiredServices.includes(sid);
                              const label = itemLabels.get(sid) || sid;
                              return (
                                <th
                                  key={sid}
                                  className="whitespace-nowrap px-2 py-2 text-center"
                                >
                                  <button
                                    type="button"
                                    aria-pressed={required}
                                    onClick={() => toggleRequiredService(sid)}
                                    title={t("点击按「{0}」筛选", label)}
                                    className={`inline-flex items-center gap-1 rounded px-1.5 py-0.5 transition-colors ${
                                      required
                                        ? "bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
                                        : "hover:text-[var(--ink)]"
                                    }`}
                                  >
                                    <span>{label}</span>
                                  </button>
                                </th>
                              );
                            })}
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[var(--line)]">
                          {grp.rows.map(renderDesktopRow)}
                        </tbody>
                      </table>
                    </div>
                  </>
                )}
              </div>
            );
          })}
        </div>
      ) : (
        /* Flat High-Density Matrix */
        <PagedList
          key={`${listKey}:${search}:${regionFilter}:${fullUnlockOnly}:${requiredServices.join(",")}`}
          items={filteredRows}
          pageSize={100}
        >
          {(page) => (
            <>
              <div className="divide-y divide-[var(--line)] md:hidden">
                {page.map(renderMobileCard)}
              </div>
              <div className="relative hidden md:block">
                <div
                  ref={scrollerRef}
                  onScroll={checkScroll}
                  className="overflow-x-auto"
                >
                  <table className="w-full border-collapse text-left text-xs">
                    <thead>
                      <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/50 text-[11px] font-semibold text-[var(--muted)]">
                        <th className="sticky-col-shadow sticky left-0 z-10 min-w-[210px] border-r border-[var(--line)] bg-[var(--surface)] px-3.5 py-2.5">
                          <span>{t("代理节点")}</span>
                          <span className="ml-1.5 font-mono text-[10px] font-normal text-[var(--muted)] tabular-nums">
                            ({filteredRows.length})
                          </span>
                        </th>
                        {serviceItems.map((sid) => {
                          const required = requiredServices.includes(sid);
                          const st = serviceStats.get(sid);
                          const label = itemLabels.get(sid) || sid;
                          return (
                            <th
                              key={sid}
                              className="whitespace-nowrap px-2 py-2 text-center"
                            >
                              <button
                                type="button"
                                aria-pressed={required}
                                onClick={() => toggleRequiredService(sid)}
                                title={t("点击按「{0}」筛选", label)}
                                className={`inline-flex flex-col items-center gap-0.5 rounded-md px-1.5 py-1 transition-colors ${
                                  required
                                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
                                    : "hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                                }`}
                              >
                                <span className="max-w-[92px] truncate">
                                  {label}
                                </span>
                                {st && st.total > 0 && (
                                  <span
                                    className="font-mono text-[10px] font-semibold tabular-nums"
                                    style={{
                                      color: getRateTone(
                                        effectiveScales,
                                        st.pct
                                      ),
                                    }}
                                  >
                                    {st.pct}%
                                  </span>
                                )}
                              </button>
                            </th>
                          );
                        })}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--line)]">
                      {page.map(renderDesktopRow)}
                    </tbody>
                    <tfoot>
                      <tr className="border-t border-[var(--line-strong)] bg-[var(--surface-2)]/50 text-[11px] font-semibold tabular-nums text-[var(--ink-2)]">
                        <td className="sticky-col-shadow sticky left-0 z-10 border-r border-[var(--line)] bg-[var(--surface-2)] px-3.5 py-2">
                          {t("完整解锁率")}
                        </td>
                        {serviceItems.map((sid) => {
                          const st = serviceStats.get(sid);
                          const fullPct =
                            st && st.total > 0
                              ? Math.round((st.full / st.total) * 100)
                              : 0;
                          return (
                            <td
                              key={sid}
                              className="whitespace-nowrap px-2 py-2 text-center"
                            >
                              {st && st.total > 0 ? (
                                <span
                                  style={{
                                    color: getRateTone(effectiveScales, fullPct),
                                  }}
                                >
                                  {st.full}/{st.total}
                                </span>
                              ) : (
                                <span className="text-[var(--muted)]">—</span>
                              )}
                            </td>
                          );
                        })}
                      </tr>
                    </tfoot>
                  </table>
                </div>
                {canScrollRight && (
                  <>
                    <div
                      aria-hidden="true"
                      className="pointer-events-none absolute inset-y-0 right-0 z-20 w-10 bg-gradient-to-l from-[var(--surface)] via-[var(--surface)]/75 to-transparent"
                    />
                    <button
                      type="button"
                      aria-label={t("更多")}
                      onClick={() => {
                        const el = scrollerRef.current;
                        if (!el) return;
                        el.scrollBy({
                          left: Math.max(220, Math.round(el.clientWidth * 0.55)),
                          behavior: "smooth",
                        });
                      }}
                      className="btn-secondary absolute right-2 top-2 z-30 inline-flex h-6 w-6 items-center justify-center rounded-md text-[var(--muted)] hover:text-[var(--ink)]"
                    >
                      <ChevronRight className="h-3.5 w-3.5" />
                    </button>
                  </>
                )}
              </div>
            </>
          )}
        </PagedList>
      )}
    </Card>
  );
}
