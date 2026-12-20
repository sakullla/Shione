import React, {
  useCallback,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { ArrowRight, ChevronDown, ChevronUp, GitBranch } from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { FlagSprite, FlagText } from "@/components/FlagText";
import { PagedList } from "@/components/PagedList";
import { Badge, Card, SearchInput } from "@/components/ui";
import { parseFlagCode } from "@/lib/flags";
import type {
  TopologyEntryGroup,
  TopologyFlowSummary,
  TopologyNodeRef,
} from "@/lib/reportMetrics";

// 8-color topology flow palette synchronized 1:1 with Go internal/report/theme.go
const LIGHT_FLOW_PALETTE = [
  "#0F628B", // Brand Petrol Blue
  "#4F46E5", // Royal Indigo
  "#D97706", // Warm Amber
  "#059669", // Emerald
  "#0284C7", // Sky
  "#9333EA", // Orchid
  "#EA580C", // Tangerine
  "#E11D48", // Rose
] as const;

const DARK_FLOW_PALETTE = [
  "#38BDF8", // Sky
  "#2DD4BF", // Teal
  "#818CF8", // Indigo
  "#34D399", // Emerald
  "#FBBF24", // Amber
  "#C084FC", // Purple
  "#FB923C", // Orange
  "#FB7185", // Rose
] as const;

const INITIAL_NODES_PER_EXIT = 12;

function nodeDotClass(node: TopologyNodeRef): string {
  if (node.queued) return "bg-[var(--muted)]/60";
  if (node.inProgress && !node.hasFailure) return "bg-[var(--info)] animate-pulse";
  return node.healthy ? "bg-[var(--ok)]" : "bg-[var(--bad)]";
}

function NodeChip({
  node,
  onSelectNode,
}: {
  node: TopologyNodeRef;
  onSelectNode: (nodeId: string) => void;
}) {
  return (
    <button
      type="button"
      onClick={() => onSelectNode(node.nodeId)}
      title={t("点击查看「{0}」诊断详情", node.name)}
      className="group/chip inline-flex max-w-full items-center gap-1.5 rounded-md border border-[var(--line)] bg-[var(--surface)] px-2 py-1 text-left text-[11px] font-medium text-[var(--ink-2)] transition-all hover:border-[var(--brand-line)] hover:bg-[var(--brand-soft)] hover:text-[var(--brand-ink)]"
    >
      <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${nodeDotClass(node)}`} />
      <span className="max-w-[165px] truncate">
        <FlagText text={node.name} size="xs" />
      </span>
      {Number.isFinite(node.minLatency) && (
        <span className="shrink-0 font-mono text-[10px] text-[var(--muted)] tabular-nums group-hover/chip:text-[var(--brand-ink)]">
          {Math.round(node.minLatency)}ms
        </span>
      )}
    </button>
  );
}

function EntryFlowRow({
  group,
  index,
  palette,
  onSelectNode,
}: {
  group: TopologyEntryGroup;
  index: number;
  palette: readonly string[];
  onSelectNode: (nodeId: string) => void;
}) {
  const accent = palette[index % palette.length];
  const [hoveredExit, setHoveredExit] = useState<string | null>(null);
  const [expandedExits, setExpandedExits] = useState<Record<string, boolean>>({});

  // Measure desktop grid vertical anchors for crisp Bézier flow curves
  const desktopGridRef = useRef<HTMLDivElement | null>(null);
  const entryBoxRef = useRef<HTMLDivElement | null>(null);
  const exitBoxRefs = useRef<Array<HTMLDivElement | null>>([]);
  const [geom, setGeom] = useState<{
    height: number;
    entryY: number;
    exitYs: number[];
  }>({ height: 0, entryY: 0, exitYs: [] });

  const measure = useCallback(() => {
    const grid = desktopGridRef.current;
    const entryEl = entryBoxRef.current;
    if (!grid || !entryEl) return;
    const gridRect = grid.getBoundingClientRect();
    if (gridRect.height <= 0) return;

    const entryRect = entryEl.getBoundingClientRect();
    const entryY = entryRect.top - gridRect.top + entryRect.height / 2;
    const exitYs = group.exits.map((_, i) => {
      const el = exitBoxRefs.current[i];
      if (!el) return entryY;
      const r = el.getBoundingClientRect();
      return r.top - gridRect.top + r.height / 2;
    });

    setGeom((prev) => {
      const sameHeight = Math.abs(prev.height - gridRect.height) < 0.5;
      const sameEntry = Math.abs(prev.entryY - entryY) < 0.5;
      const sameExits =
        prev.exitYs.length === exitYs.length &&
        prev.exitYs.every((v, i) => Math.abs(v - exitYs[i]) < 0.5);
      if (sameHeight && sameEntry && sameExits) return prev;
      return { height: gridRect.height, entryY, exitYs };
    });
  }, [group.exits]);

  useLayoutEffect(() => {
    measure();
    const grid = desktopGridRef.current;
    if (!grid || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => measure());
    ro.observe(grid);
    return () => ro.disconnect();
  }, [measure, expandedExits]);

  const toggleExpandExit = (key: string) => {
    setExpandedExits((prev) => ({ ...prev, [key]: !prev[key] }));
  };

  return (
    <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-3 sm:p-4">
      {/* Desktop 3-column Entry -> SVG Bézier Ribbons -> Exits */}
      <div
        ref={desktopGridRef}
        className="hidden md:grid md:grid-cols-[232px_96px_1fr] md:items-stretch"
      >
        {/* Left: Entry Anchor Card */}
        <div className="flex items-center">
          <div
            ref={entryBoxRef}
            className="w-full rounded-xl border border-[var(--line)] bg-[var(--surface)] p-3 shadow-[var(--shadow-xs)]"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                <span
                  className="h-2 w-2 rounded-full"
                  style={{ backgroundColor: accent }}
                />
                {t("入口")} #{index + 1}
              </span>
              <Badge tone="neutral" className="tabular-nums">
                {group.totalNodes} {t("节点")}
              </Badge>
            </div>
            <div className="mt-1.5 flex items-center gap-1.5 text-xs font-semibold leading-snug text-[var(--ink)]">
              {parseFlagCode(group.flag) ? (
                <FlagSprite code={group.flag} size="sm" />
              ) : (
                group.flag && <span className="shrink-0">{group.flag}</span>
              )}
              <span className="break-words">
                <FlagText text={group.region || group.label} size="sm" />
              </span>
            </div>
            {(group.asn || group.organization) && (
              <div className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px] text-[var(--muted)]">
                {group.asn && (
                  <span className="rounded bg-[var(--surface-2)] px-1 py-px font-mono text-[10px]">
                    AS{group.asn}
                  </span>
                )}
                {group.organization && (
                  <span className="truncate">{group.organization}</span>
                )}
              </div>
            )}
            <div className="mt-2 flex items-center justify-between border-t border-[var(--line)] pt-1.5 text-[10px] text-[var(--muted)] tabular-nums">
              <span>
                {group.exits.length} {t("个出口")}
              </span>
              <span
                className={
                  group.healthyCount === group.totalNodes
                    ? "font-medium text-[var(--ok)]"
                    : group.healthyCount === 0
                      ? "font-medium text-[var(--bad)]"
                      : "font-medium text-[var(--warn)]"
                }
              >
                {t("正常")} {group.healthyCount}/{group.totalNodes}
              </span>
            </div>
          </div>
        </div>

        {/* Center: Pure SVG Bézier Flow Connectors (out-of-flow so grid height shrinks cleanly) */}
        <div className="relative min-h-0 overflow-visible" aria-hidden="true">
          {geom.height > 0 && (
            <svg
              viewBox={`0 0 96 ${geom.height}`}
              preserveAspectRatio="none"
              className="absolute inset-0 block h-full w-full overflow-visible"
            >
              {/* Entry origin dot */}
              <circle
                cx="3"
                cy={geom.entryY}
                r="3.2"
                fill={accent}
                fillOpacity="0.9"
              />
              {group.exits.map((ex, idx) => {
                const targetY = geom.exitYs[idx] ?? geom.entryY;
                const isHovered = hoveredExit === ex.key;
                const isDimmed = hoveredExit !== null && !isHovered;
                const strokeW = Math.max(
                  1.5,
                  Math.min(7, 1.5 + ex.share * 5.5)
                );
                const d = `M 3 ${geom.entryY} C 44 ${geom.entryY}, 52 ${targetY}, 93 ${targetY}`;
                return (
                  <g
                    key={ex.key}
                    onMouseEnter={() => setHoveredExit(ex.key)}
                    onMouseLeave={() => setHoveredExit(null)}
                    className="cursor-pointer"
                  >
                    <path
                      d={d}
                      fill="none"
                      stroke={accent}
                      strokeWidth={isHovered ? strokeW + 1 : strokeW}
                      strokeOpacity={isHovered ? 0.85 : isDimmed ? 0.14 : 0.36}
                      strokeLinecap="round"
                      className="transition-all duration-150"
                    />
                    <circle
                      cx="93"
                      cy={targetY}
                      r={isHovered ? 3.5 : 2.6}
                      fill={accent}
                      fillOpacity={isHovered ? 0.95 : isDimmed ? 0.25 : 0.72}
                    />
                  </g>
                );
              })}
            </svg>
          )}
        </div>

        {/* Right: Aggregated Exit Cards with Clickable Nodes */}
        <div className="flex flex-col justify-center gap-2.5">
          {group.exits.map((ex, idx) => {
            const isHovered = hoveredExit === ex.key;
            const expanded = Boolean(expandedExits[ex.key]);
            const visibleNodes = expanded
              ? ex.nodes
              : ex.nodes.slice(0, INITIAL_NODES_PER_EXIT);
            const hiddenCount = ex.nodes.length - visibleNodes.length;
            const sharePct = Math.max(1, Math.round(ex.share * 100));

            return (
              <div
                key={ex.key}
                ref={(el) => {
                  exitBoxRefs.current[idx] = el;
                }}
                onMouseEnter={() => setHoveredExit(ex.key)}
                onMouseLeave={() => setHoveredExit(null)}
                className={`rounded-xl border p-3 transition-all ${
                  isHovered
                    ? "border-[var(--brand-line)] bg-[var(--surface)] shadow-[var(--shadow-xs)]"
                    : "border-[var(--line)] bg-[var(--surface)]/95"
                }`}
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-xs">
                    {parseFlagCode(ex.flag) ? (
                      <FlagSprite code={ex.flag} size="sm" />
                    ) : (
                      ex.flag && <span>{ex.flag}</span>
                    )}
                    <span className="font-semibold text-[var(--ink)]">
                      <FlagText text={ex.region || ex.label} size="sm" />
                    </span>
                    {ex.asn && (
                      <span className="rounded bg-[var(--surface-2)] px-1.5 py-px font-mono text-[10px] text-[var(--muted)]">
                        AS{ex.asn}
                      </span>
                    )}
                    {ex.organization && (
                      <span className="truncate text-[11px] text-[var(--muted)]">
                        {ex.organization}
                      </span>
                    )}
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5 text-[11px] tabular-nums">
                    <span className="font-mono text-[10px] text-[var(--muted)]">
                      {sharePct}%
                    </span>
                    <Badge
                      tone={
                        ex.healthyCount === ex.nodes.length
                          ? "ok"
                          : ex.healthyCount === 0
                            ? "bad"
                            : "warn"
                      }
                    >
                      {ex.healthyCount}/{ex.nodes.length}
                    </Badge>
                  </div>
                </div>

                <div className="mt-2 flex flex-wrap gap-1.5">
                  {visibleNodes.map((node) => (
                    <NodeChip
                      key={node.nodeId}
                      node={node}
                      onSelectNode={onSelectNode}
                    />
                  ))}
                  {hiddenCount > 0 && (
                    <button
                      type="button"
                      onClick={() => toggleExpandExit(ex.key)}
                      className="inline-flex items-center gap-0.5 rounded-md border border-dashed border-[var(--line-strong)] px-2 py-1 text-[11px] font-medium text-[var(--brand-ink)] hover:bg-[var(--brand-soft)]"
                    >
                      <ChevronDown className="h-3 w-3" />+{hiddenCount}
                    </button>
                  )}
                  {expanded && ex.nodes.length > INITIAL_NODES_PER_EXIT && (
                    <button
                      type="button"
                      onClick={() => toggleExpandExit(ex.key)}
                      className="inline-flex items-center gap-0.5 rounded-md border border-[var(--line)] px-2 py-1 text-[11px] font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                    >
                      <ChevronUp className="h-3 w-3" />
                      {t("收起")}
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Mobile Hierarchical Entry -> Exit Flow Card */}
      <div className="space-y-2.5 md:hidden">
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0">
            <div className="flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--muted)]">
              <span
                className="h-2 w-2 rounded-full"
                style={{ backgroundColor: accent }}
              />
              {t("入口")} #{index + 1}
            </div>
            <div className="mt-0.5 text-xs font-semibold text-[var(--ink)]">
              <FlagText text={group.label} size="sm" />
            </div>
          </div>
          <Badge tone="neutral" className="tabular-nums">
            {group.totalNodes} {t("节点")}
          </Badge>
        </div>

        <div
          className="ml-1 space-y-2 border-l-2 pl-3"
          style={{ borderColor: accent }}
        >
          {group.exits.map((ex) => {
            const expanded = Boolean(expandedExits[ex.key]);
            const visibleNodes = expanded
              ? ex.nodes
              : ex.nodes.slice(0, 8);
            const hiddenCount = ex.nodes.length - visibleNodes.length;
            return (
              <div
                key={ex.key}
                className="rounded-lg border border-[var(--line)] bg-[var(--surface)] p-2.5"
              >
                <div className="flex flex-wrap items-center justify-between gap-1.5 text-xs">
                  <span className="inline-flex min-w-0 items-center gap-1 font-medium text-[var(--ink)]">
                    <ArrowRight className="h-3 w-3 shrink-0 text-[var(--muted)]" />
                    <span className="truncate">{ex.label}</span>
                  </span>
                  <Badge
                    tone={
                      ex.healthyCount === ex.nodes.length
                        ? "ok"
                        : ex.healthyCount === 0
                          ? "bad"
                          : "warn"
                    }
                    className="tabular-nums"
                  >
                    {ex.healthyCount}/{ex.nodes.length}
                  </Badge>
                </div>
                <div className="mt-2 flex flex-wrap gap-1.5">
                  {visibleNodes.map((node) => (
                    <NodeChip
                      key={node.nodeId}
                      node={node}
                      onSelectNode={onSelectNode}
                    />
                  ))}
                  {hiddenCount > 0 && (
                    <button
                      type="button"
                      onClick={() => toggleExpandExit(ex.key)}
                      className="inline-flex items-center gap-0.5 rounded-md border border-dashed border-[var(--line-strong)] px-2 py-1 text-[11px] font-medium text-[var(--brand-ink)]"
                    >
                      <ChevronDown className="h-3 w-3" />+{hiddenCount}
                    </button>
                  )}
                  {expanded && ex.nodes.length > 8 && (
                    <button
                      type="button"
                      onClick={() => toggleExpandExit(ex.key)}
                      className="inline-flex items-center gap-0.5 rounded-md border border-[var(--line)] px-2 py-1 text-[11px] font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                    >
                      <ChevronUp className="h-3 w-3" />
                      {t("收起")}
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}

export function TopologyFlowView({
  flow,
  listKey,
  onSelectNode,
}: {
  flow: TopologyFlowSummary;
  listKey: string;
  onSelectNode: (nodeId: string) => void;
}) {
  const { theme } = useApp();
  const [query, setQuery] = useState("");
  const palette = theme === "dark" ? DARK_FLOW_PALETTE : LIGHT_FLOW_PALETTE;

  const filteredEntries = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return flow.entries;
    const out: TopologyEntryGroup[] = [];
    for (const entry of flow.entries) {
      const entryMatch =
        entry.label.toLowerCase().includes(q) ||
        entry.organization.toLowerCase().includes(q) ||
        (entry.asn ? `as${entry.asn}`.includes(q) : false);
      if (entryMatch) {
        out.push(entry);
        continue;
      }
      const matchingExits = entry.exits
        .map((ex) => {
          const exitMatch =
            ex.label.toLowerCase().includes(q) ||
            ex.organization.toLowerCase().includes(q) ||
            (ex.asn ? `as${ex.asn}`.includes(q) : false);
          if (exitMatch) return ex;
          const matchingNodes = ex.nodes.filter((n) =>
            n.name.toLowerCase().includes(q)
          );
          if (matchingNodes.length === 0) return null;
          return {
            ...ex,
            nodes: matchingNodes,
            healthyCount: matchingNodes.filter((n) => n.healthy).length,
          };
        })
        .filter((x): x is NonNullable<typeof x> => Boolean(x));

      if (matchingExits.length > 0) {
        const total = matchingExits.reduce((acc, e) => acc + e.nodes.length, 0);
        const healthy = matchingExits.reduce(
          (acc, e) => acc + e.healthyCount,
          0
        );
        out.push({
          ...entry,
          totalNodes: total,
          healthyCount: healthy,
          exits: matchingExits.map((e) => ({
            ...e,
            share: total > 0 ? e.nodes.length / total : 0,
          })),
        });
      }
    }
    return out;
  }, [flow.entries, query]);

  if (flow.entries.length === 0) return null;

  return (
    <Card
      title={
        <span className="inline-flex items-center gap-2">
          <GitBranch className="h-4 w-4 text-[var(--brand)]" />
          <span>{t("入口 → 出口拓扑分流")}</span>
        </span>
      }
      subtitle={t(
        "共 {0} 个入口网络分流至 {1} 个出口，点击任意节点可直接打开诊断抽屉。",
        flow.entryCount,
        flow.exitCount
      )}
      actions={
        (flow.entryCount > 3 || flow.nodeCount > 18) && (
          <SearchInput
            size="sm"
            value={query}
            onChange={setQuery}
            placeholder={t("筛选地区、ASN 或节点名…")}
            aria-label={t("筛选地区、ASN 或节点名…")}
            containerClassName="w-full sm:w-56"
          />
        )
      }
    >
      {filteredEntries.length === 0 ? (
        <div className="py-8 text-center text-xs text-[var(--muted)]">
          {t("没有匹配的拓扑分流路径")}
        </div>
      ) : (
        <div className="space-y-3">
          <PagedList
            key={`${listKey}:${query}`}
            items={filteredEntries}
            pageSize={8}
          >
            {(page, offset) =>
              page.map((group, idx) => (
                <EntryFlowRow
                  key={group.key}
                  group={group}
                  index={offset + idx}
                  palette={palette}
                  onSelectNode={onSelectNode}
                />
              ))
            }
          </PagedList>
        </div>
      )}
    </Card>
  );
}
