import React, { useMemo, useState } from "react";
import {
  Activity,
  AlertTriangle,
  ChevronLeft,
  ChevronRight,
  Loader2,
  PanelRightOpen,
  RotateCcw,
  Search,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { FlagText } from "@/components/FlagText";
import { Badge } from "@/components/ui";
import { DiagnosticReport } from "./DiagnosticReport";
import { readableReason } from "@/lib/format";
import {
  diagnosticLabels,
  diagnosticMs as ms,
  hopRTT,
  labelForSegment,
  loadedDelta,
  routeSides,
  type DiagnosticMode,
  type Observation,
} from "@/lib/diagnostics";
import type { NormalizedReportRow } from "@/lib/reportMetrics";
import type { Measurement, NetworkInfo, TaskResult } from "@/types/api";

export interface DiagnosticWorkspaceProps {
  mode: DiagnosticMode;
  result: TaskResult;
  rows: NormalizedReportRow<Measurement, NetworkInfo>[];
  activeBackend: string;
  backends: string[];
  backendNames?: Record<string, string>;
  onSelectBackend?: (backendId: string) => void;
  selectedNodeId: string;
  onSelectNodeId: (nodeId: string) => void;
  privateView?: boolean;
  /** Only provided in authenticated TaskDetailPage; strictly undefined in SharePage & InviteReportView. */
  bgpGroup?: string;
  isActive?: boolean;
  /** Optional inline re-diagnostic launcher (TaskDetailPage when authorized & non-ephemeral). */
  renderDiagnosticAction?: (nodeId: string) => React.ReactNode;
  reviewExpanded?: boolean;
  onToggleReview?: (open: boolean) => void;
  /** Optional button to open the side drawer for non-diagnostic metrics (speed chart, unlocks, etc.). */
  onOpenNodeDrawer?: (nodeId: string) => void;
}

function getRowStatusMeta(
  row: NormalizedReportRow<Measurement, NetworkInfo>
): { tone: "ok" | "warn" | "bad" | "info"; label: string } {
  const route = row.measurements.get("diagnostics.route");
  const hasRoute = Boolean(route?.diagnostic);
  const partialRoute =
    route?.status === "partial" ||
    (route?.status === "success" && !row.healthy && hasRoute);

  if (row.queued) return { tone: "info", label: t("排队中") };
  if (row.inProgress && !row.hasFailure) {
    return { tone: "info", label: t("检测中") };
  }
  if (partialRoute) return { tone: "warn", label: t("部分完成") };
  if (row.healthy) {
    return { tone: "ok", label: hasRoute ? t("观测完成") : t("正常") };
  }
  return { tone: "bad", label: t("存在异常") };
}

function summarizeNodeObservation(
  row: NormalizedReportRow<Measurement, NetworkInfo>,
  fallbackMode: DiagnosticMode
): string {
  const measurements = Array.from(row.measurements.values());
  const obsList: { m: Measurement; o: Observation }[] = [];
  for (const m of measurements) {
    if (m.diagnostic?.mode && Object.hasOwn(diagnosticLabels, m.diagnostic.mode)) {
      obsList.push({ m, o: m.diagnostic });
    }
  }
  if (!obsList.length) {
    if (row.queued) return t("排队中");
    if (row.inProgress) return t("观测中…");
    return t("暂无结果");
  }

  const primary =
    obsList.find(
      ({ m, o }) =>
        !(
          o.mode === "loaded" &&
          m.item_id === "latency.tcp" &&
          obsList.some(
            (x) =>
              x.m.item_id.startsWith("bandwidth.") && x.o.mode === "loaded"
          )
        )
    )?.o ?? obsList[0].o;

  const mode = primary.mode || fallbackMode;
  const sides = routeSides(mode);
  if (sides.length) {
    return sides
      .map((side) => {
        const seg = primary.segments?.find((s) => s.side === side);
        if (!seg) return "—";
        const rtt = hopRTT(seg.destination);
        if (rtt != null) return ms(rtt);
        return labelForSegment(seg);
      })
      .join(" / ");
  }

  if (mode === "stability") {
    return primary.idle?.median_ms != null
      ? `${t("中位数")} ${ms(primary.idle.median_ms)}`
      : t("样本不足");
  }

  if (mode === "loaded") {
    return loadedDelta(primary);
  }

  if (mode === "http_timing") {
    const parts: string[] = [];
    if (primary.phases_ms?.ttfb != null) {
      parts.push(`TTFB ${ms(primary.phases_ms.ttfb)}`);
    }
    if (primary.http_status) {
      parts.push(`HTTP ${primary.http_status}`);
    }
    return parts.join(" · ") || t("无法观测");
  }

  return "";
}

const DOT_CLASS: Record<"ok" | "warn" | "bad" | "info", string> = {
  ok: "bg-[var(--ok)]",
  warn: "bg-[var(--warn)]",
  bad: "bg-[var(--bad)]",
  info: "bg-[var(--info)]",
};

export function DiagnosticWorkspace({
  mode,
  rows,
  activeBackend,
  backends,
  backendNames,
  onSelectBackend,
  selectedNodeId,
  onSelectNodeId,
  privateView = false,
  bgpGroup,
  isActive = false,
  renderDiagnosticAction,
  reviewExpanded = false,
  onToggleReview,
  onOpenNodeDrawer,
}: DiagnosticWorkspaceProps) {
  const [nodeSearch, setNodeSearch] = useState("");

  const activeRow = useMemo(() => {
    if (!rows.length) return null;
    if (selectedNodeId) {
      const found = rows.find((r) => r.nodeId === selectedNodeId);
      if (found) return found;
    }
    return rows[0];
  }, [rows, selectedNodeId]);

  const filteredRows = useMemo(() => {
    const q = nodeSearch.trim().toLowerCase();
    if (!q) return rows;
    return rows.filter(
      (r) =>
        r.name.toLowerCase().includes(q) ||
        r.protocol.toLowerCase().includes(q)
    );
  }, [rows, nodeSearch]);

  const counts = useMemo(() => {
    let ok = 0;
    let issues = 0;
    for (const r of rows) {
      if (r.queued || (r.inProgress && !r.hasFailure)) continue;
      if (r.healthy) ok++;
      else issues++;
    }
    return { total: rows.length, ok, issues };
  }, [rows]);

  const activeIndex = useMemo(
    () => (activeRow ? rows.findIndex((r) => r.nodeId === activeRow.nodeId) : -1),
    [rows, activeRow]
  );

  const backendLabel = backendNames?.[activeBackend] || activeBackend;
  const isSingleNode = rows.length <= 1;

  const activeMeasurements = useMemo(
    () => (activeRow ? Array.from(activeRow.measurements.values()) : []),
    [activeRow]
  );

  const hasDiagnosticPayload = useMemo(
    () =>
      activeMeasurements.some(
        (m) =>
          Boolean(m.diagnostic?.mode) &&
          Object.hasOwn(diagnosticLabels, m.diagnostic!.mode)
      ),
    [activeMeasurements]
  );

  const failureReasons = useMemo(() => {
    if (hasDiagnosticPayload) return [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const m of activeMeasurements) {
      const r = readableReason(m);
      if (r && !seen.has(r)) {
        seen.add(r);
        out.push(r);
      }
    }
    return out;
  }, [hasDiagnosticPayload, activeMeasurements]);

  if (!activeRow) {
    return null;
  }

  const activeStatus = getRowStatusMeta(activeRow);

  return (
    <section
      aria-label={t("诊断主画布")}
      className="diag-canvas space-y-4 rounded-2xl p-3.5 sm:p-5"
    >
      {/* Workspace Top Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2.5 border-b border-[var(--line)] pb-3">
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone="brand">
            <Activity className="h-3 w-3" />
            {t(diagnosticLabels[mode] || "线路诊断")}
          </Badge>
          <span className="text-xs font-medium text-[var(--ink-2)] tabular-nums">
            {t("{0} 个节点", counts.total)}
          </span>
          {!isSingleNode && (counts.ok > 0 || counts.issues > 0) && (
            <div className="flex items-center gap-1.5 text-[11px] tabular-nums">
              {counts.ok > 0 && (
                <Badge tone="ok">{t("正常 {0}", counts.ok)}</Badge>
              )}
              {counts.issues > 0 && (
                <Badge tone="warn">{t("异常 {0}", counts.issues)}</Badge>
              )}
            </div>
          )}
          {isActive && (
            <Badge tone="info" dot>
              {t("实时观测中")}
            </Badge>
          )}
        </div>

        {/* Multi-backend switcher inside workspace */}
        {backends.length > 1 && onSelectBackend && (
          <div
            className="diag-pill-group max-w-full overflow-x-auto"
            role="group"
            aria-label={t("切换测速后端")}
          >
            {backends.map((bid) => (
              <button
                key={bid}
                type="button"
                data-active={activeBackend === bid}
                aria-pressed={activeBackend === bid}
                onClick={() => onSelectBackend(bid)}
                className="diag-pill shrink-0"
              >
                {backendNames?.[bid] || bid}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Main Content Layout: Full width for single node, Node Switcher + Canvas for multi-node */}
      <div
        className={
          isSingleNode
            ? "space-y-4"
            : "grid grid-cols-1 gap-4 lg:grid-cols-[264px_minmax(0,1fr)] lg:items-start xl:grid-cols-[288px_minmax(0,1fr)]"
        }
      >
        {/* Multi-node switcher sidebar / top panel */}
        {!isSingleNode && (
          <aside
            aria-label={t("诊断节点列表")}
            className="diag-card space-y-2.5 rounded-2xl p-2.5 lg:sticky lg:top-20"
          >
            <div className="flex items-center justify-between gap-2 px-1">
              <span className="text-xs font-semibold text-[var(--ink)]">
                {t("诊断节点")}
              </span>
              <span className="font-mono text-[11px] text-[var(--muted)] tabular-nums">
                {filteredRows.length}/{rows.length}
              </span>
            </div>

            {rows.length > 4 && (
              <div className="relative">
                <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--muted)]" />
                <input
                  type="search"
                  value={nodeSearch}
                  onChange={(e) => setNodeSearch(e.target.value)}
                  placeholder={t("筛选节点…")}
                  aria-label={t("筛选诊断节点")}
                  className="field-input h-8 w-full rounded-lg py-1 pl-8 pr-7 text-xs"
                />
                {nodeSearch && (
                  <button
                    type="button"
                    onClick={() => setNodeSearch("")}
                    aria-label={t("清除搜索")}
                    className="absolute right-1.5 top-1/2 inline-flex h-5 w-5 -translate-y-1/2 items-center justify-center rounded text-[var(--muted)] hover:text-[var(--ink)]"
                  >
                    <X className="h-3 w-3" />
                  </button>
                )}
              </div>
            )}

            <div className="max-h-56 space-y-1 overflow-y-auto pr-0.5 lg:max-h-[calc(100vh-15rem)]">
              {filteredRows.length === 0 ? (
                <p className="px-2 py-4 text-center text-xs text-[var(--muted)]">
                  {t("没有匹配的节点")}
                </p>
              ) : (
                filteredRows.map((row) => {
                  const selected = row.nodeId === activeRow.nodeId;
                  const meta = getRowStatusMeta(row);
                  const preview = summarizeNodeObservation(row, mode);
                  return (
                    <button
                      key={row.nodeId}
                      type="button"
                      onClick={() => onSelectNodeId(row.nodeId)}
                      aria-current={selected ? "true" : undefined}
                      className={`w-full rounded-xl border px-2.5 py-2 text-left transition-colors ${
                        selected
                          ? "border-[var(--brand)] bg-[var(--brand-soft)]/70 shadow-[var(--shadow-xs)]"
                          : "border-transparent bg-transparent hover:border-[var(--line)] hover:bg-[var(--diag-surface-subtle)]"
                      }`}
                    >
                      <div className="flex items-center gap-2">
                        <span
                          aria-hidden="true"
                          className={`h-2 w-2 shrink-0 rounded-full ${DOT_CLASS[meta.tone]}`}
                        />
                        <span className="min-w-0 flex-1 truncate text-xs font-semibold text-[var(--ink)]">
                          <FlagText text={row.name} size="xs" />
                        </span>
                      </div>
                      <div className="mt-1 flex items-center justify-between gap-2 pl-4 text-[11px] tabular-nums">
                        <span className="truncate font-mono text-[var(--muted)]">
                          {preview}
                        </span>
                        {row.protocol && (
                          <span className="shrink-0 rounded bg-[var(--surface-2)]/80 px-1 py-0.5 font-mono text-[9.5px] uppercase text-[var(--muted)]">
                            {row.protocol}
                          </span>
                        )}
                      </div>
                    </button>
                  );
                })
              )}
            </div>
          </aside>
        )}

        {/* Primary Diagnostic Canvas */}
        <div className="min-w-0 space-y-4">
          {/* Active Node Header Strip */}
          <div className="diag-card flex flex-wrap items-center justify-between gap-2.5 rounded-2xl px-4 py-3">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <h2 className="min-w-0 break-words text-[15px] font-semibold text-[var(--ink)]">
                <FlagText text={activeRow.name} size="md" />
              </h2>
              {activeRow.protocol && (
                <Badge tone="neutral">{activeRow.protocol.toUpperCase()}</Badge>
              )}
              <Badge tone={activeStatus.tone} dot>
                {activeStatus.label}
              </Badge>
              {backendLabel && (
                <span className="text-[11px] text-[var(--muted)]">
                  · {backendLabel}
                </span>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {!isSingleNode && (
                <div className="flex items-center gap-0.5 rounded-lg border border-[var(--line)] bg-[var(--diag-surface-subtle)] p-0.5 font-mono text-[11px] tabular-nums text-[var(--muted)]">
                  <button
                    type="button"
                    disabled={activeIndex <= 0}
                    onClick={() =>
                      activeIndex > 0 &&
                      onSelectNodeId(rows[activeIndex - 1].nodeId)
                    }
                    aria-label={t("上一个节点")}
                    title={t("上一个节点")}
                    className="inline-flex h-6 w-6 items-center justify-center rounded-md transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)] disabled:opacity-35"
                  >
                    <ChevronLeft className="h-3.5 w-3.5" />
                  </button>
                  <span className="px-1.5 text-[10.5px] font-semibold text-[var(--ink-2)]">
                    {activeIndex + 1}/{rows.length}
                  </span>
                  <button
                    type="button"
                    disabled={activeIndex < 0 || activeIndex >= rows.length - 1}
                    onClick={() =>
                      activeIndex >= 0 &&
                      activeIndex < rows.length - 1 &&
                      onSelectNodeId(rows[activeIndex + 1].nodeId)
                    }
                    aria-label={t("下一个节点")}
                    title={t("下一个节点")}
                    className="inline-flex h-6 w-6 items-center justify-center rounded-md transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)] disabled:opacity-35"
                  >
                    <ChevronRight className="h-3.5 w-3.5" />
                  </button>
                </div>
              )}

              {renderDiagnosticAction && onToggleReview && (
                <button
                  type="button"
                  onClick={() => onToggleReview(!reviewExpanded)}
                  aria-expanded={reviewExpanded}
                  className={`inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-semibold transition-colors ${
                    reviewExpanded
                      ? "btn-primary"
                      : "btn-secondary border-[var(--brand-line)] text-[var(--brand-ink)]"
                  }`}
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  <span>{t("重新诊断")}</span>
                </button>
              )}

              {onOpenNodeDrawer && (
                <button
                  type="button"
                  onClick={() => onOpenNodeDrawer(activeRow.nodeId)}
                  className="btn-ghost inline-flex items-center gap-1 rounded-xl px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                  title={t("打开节点完整信息抽屉")}
                >
                  <PanelRightOpen className="h-3.5 w-3.5" />
                  <span className="hidden sm:inline">{t("节点详情")}</span>
                </button>
              )}
            </div>
          </div>

          {/* Inline Re-Diagnostic Review & Launch Panel (TaskDetailPage only) */}
          {reviewExpanded && renderDiagnosticAction && (
            <div className="diag-card space-y-3 rounded-2xl border-[var(--diag-border-strong)] p-4">
              <div className="flex items-center justify-between gap-2 border-b border-[var(--line)] pb-2.5">
                <div className="space-y-0.5">
                  <h3 className="text-sm font-semibold text-[var(--ink)]">
                    {t("核对配置并重新诊断")}
                  </h3>
                  <p className="text-xs text-[var(--muted)]">
                    {t("请核对当前分段、目标和开销，确认后发起新的诊断任务。")}
                  </p>
                </div>
                {onToggleReview && (
                  <button
                    type="button"
                    onClick={() => onToggleReview(false)}
                    aria-label={t("关闭")}
                    className="btn-ghost inline-flex h-7 w-7 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
                  >
                    <X className="h-4 w-4" />
                  </button>
                )}
              </div>
              {renderDiagnosticAction(activeRow.nodeId)}
            </div>
          )}

          {/* Main Diagnostic Report or Pending/Error State */}
          {hasDiagnosticPayload ? (
            <DiagnosticReport
              key={`${activeRow.nodeId}:${activeBackend}`}
              measurements={activeMeasurements}
              privateView={privateView}
              group={bgpGroup}
              backend={backendLabel}
              nodeName={activeRow.name}
              layout="workspace"
              wide={isSingleNode}
            />
          ) : activeRow.queued || activeRow.inProgress || isActive ? (
            <div className="diag-card flex flex-col items-center justify-center gap-2.5 rounded-2xl px-4 py-10 text-center">
              <Loader2 className="h-5 w-5 animate-spin text-[var(--brand)]" />
              <p className="text-sm font-medium text-[var(--ink)]">
                {activeRow.queued
                  ? t("该节点排队等待观测…")
                  : t("该节点正在观测中，结果就绪后将自动呈现…")}
              </p>
              <p className="text-xs text-[var(--muted)]">
                {t("实时刷新期间将保留您当前的节点选择与筛选状态。")}
              </p>
            </div>
          ) : (
            <div className="diag-card space-y-2 rounded-2xl px-4 py-6">
              <div className="flex items-center gap-2 text-sm font-semibold text-[var(--warn)]">
                <AlertTriangle className="h-4 w-4 shrink-0" />
                <span>{t("该节点未返回诊断观测数据")}</span>
              </div>
              {failureReasons.length > 0 ? (
                <ul className="space-y-1 pl-6 text-xs text-[var(--ink-2)]">
                  {failureReasons.map((reason, idx) => (
                    <li key={idx} className="list-disc">
                      {reason}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="pl-6 text-xs text-[var(--muted)]">
                  {t("请切换其他节点或查看节点明细表了解完整检测状态。")}
                </p>
              )}
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
