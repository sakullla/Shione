import React, { useEffect, useState } from "react";
import {
  Activity,
  AlertCircle,
  AlertTriangle,
  Check,
  Clock,
  Gauge,
  Lock,
  Radio,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import {
  diagnosticBlock,
  diagnosticBudget,
  diagnosticLabels,
  routeSides,
  type DiagnosticBackend,
  type DiagnosticBudget,
  type DiagnosticMode,
} from "@/lib/diagnostics";

export interface LoadedDirectionControl {
  label: string;
  checked: boolean;
  disabled?: boolean;
  title?: string;
  onToggle: () => void;
}

export interface DiagnosticPickerProps {
  backends: DiagnosticBackend[];
  items: string[];
  mode: DiagnosticMode;
  onChange: (mode: DiagnosticMode) => void;
  count?: number;
  params?: DiagnosticBudget;
  disabled?: boolean;
  readOnly?: boolean;
  /** Optional diff summary shown after HTTP 409 config version conflict */
  configChangedNotice?: string;
  /** Compact layout hint for drawers and narrow panels */
  compact?: boolean;
  /** Inline download/upload bandwidth direction controls for loaded latency mode */
  loadedDirectionControls?: {
    download?: LoadedDirectionControl;
    upload?: LoadedDirectionControl;
  };
  /** Hide the internal reset button when parent provides a dedicated mode switcher */
  hideResetButton?: boolean;
}

type RouteDepth = "mtr" | "trace";
type RouteDirection = "entry" | "exit" | "both";

const ROUTE_DIRECTIONS: readonly { id: RouteDirection; label: () => string }[] = [
  { id: "entry", label: () => t("入口") },
  { id: "exit", label: () => t("出口") },
  { id: "both", label: () => t("双向") },
];

const APP_MODES: readonly {
  mode: "stability" | "loaded" | "http_timing";
  desc: () => string;
  icon: React.ReactNode;
}[] = [
  {
    mode: "stability",
    desc: () => t("连续握手采样，观测中位数、P95 与相邻抖动"),
    icon: <Activity className="h-3.5 w-3.5" />,
  },
  {
    mode: "loaded",
    desc: () => t("对比空闲与下载或上传期间的延迟增量"),
    icon: <Gauge className="h-3.5 w-3.5" />,
  },
  {
    mode: "http_timing",
    desc: () => t("拆解 DNS、建连、TLS 与首字节等待耗时"),
    icon: <Clock className="h-3.5 w-3.5" />,
  },
];

function parseRouteMode(
  mode: DiagnosticMode
): { depth: RouteDepth; dir: RouteDirection } | null {
  if (mode === "mtr_entry") return { depth: "mtr", dir: "entry" };
  if (mode === "mtr_exit") return { depth: "mtr", dir: "exit" };
  if (mode === "mtr_both") return { depth: "mtr", dir: "both" };
  if (mode === "trace_entry") return { depth: "trace", dir: "entry" };
  if (mode === "trace_exit") return { depth: "trace", dir: "exit" };
  if (mode === "trace_both") return { depth: "trace", dir: "both" };
  return null;
}

function buildRouteMode(depth: RouteDepth, dir: RouteDirection): DiagnosticMode {
  return `${depth}_${dir}` as DiagnosticMode;
}

function activeModeHint(mode: DiagnosticMode): string {
  switch (mode) {
    case "mtr_entry":
      return t("多轮探测后端至节点入口的逐跳延迟与丢包");
    case "mtr_exit":
      return t("多轮探测出口探针至预设目标的逐跳表现");
    case "mtr_both":
      return t("同时对照入口段与出口段的多轮逐跳路由");
    case "trace_entry":
      return t("单轮快速快照后端至节点入口的当前路径");
    case "trace_exit":
      return t("单轮快速快照出口探针至目标的当前路径");
    case "trace_both":
      return t("单轮快速对照入口与出口两段当前路由");
    case "stability":
      return t("连续握手采样，观测中位数、P95 与相邻抖动");
    case "loaded":
      return t("按所选方向测速并计入流量，不会自动添加未勾选的带宽测试。");
    case "http_timing":
      return t("拆解 DNS、建连、TLS 与首字节等待耗时");
    default:
      return "";
  }
}

export function DiagnosticPicker({
  backends,
  items,
  mode,
  onChange,
  count,
  params,
  disabled,
  readOnly,
  configChangedNotice,
  loadedDirectionControls,
  hideResetButton = false,
}: DiagnosticPickerProps) {
  const parsedRoute = parseRouteMode(mode);
  const [routeDepth, setRouteDepth] = useState<RouteDepth>(
    parsedRoute?.depth || "mtr"
  );

  useEffect(() => {
    if (parsedRoute) {
      setRouteDepth(parsedRoute.depth);
    }
  }, [parsedRoute?.depth]);

  const activeDepth: RouteDepth = parsedRoute ? parsedRoute.depth : routeDepth;
  const activeDir: RouteDirection | null = parsedRoute ? parsedRoute.dir : null;

  const error = diagnosticBlock(mode, backends, items, count);
  const sides = routeSides(mode);
  const isTrace = mode.startsWith("trace_");
  const bindingReason = (candidate: DiagnosticMode) =>
    diagnosticBlock(candidate, backends, items);

  const visibleBackends = backends.filter(
    (b) =>
      Boolean(
        b.diagnostics && !b.diagnostics.unavailable && b.state !== "offline"
      )
  );
  const hasDownload = items.includes("bandwidth.download");
  const hasUpload = items.includes("bandwidth.upload");

  const loadedCanPickInline = Boolean(
    !readOnly &&
      loadedDirectionControls &&
      ((loadedDirectionControls.download &&
        !loadedDirectionControls.download.disabled &&
        !diagnosticBlock("loaded", backends, [
          ...items,
          "bandwidth.download",
        ])) ||
        (loadedDirectionControls.upload &&
          !loadedDirectionControls.upload.disabled &&
          !diagnosticBlock("loaded", backends, [...items, "bandwidth.upload"])))
  );

  function handleDepthChange(nextDepth: RouteDepth) {
    if (disabled) return;
    setRouteDepth(nextDepth);
    if (activeDir) {
      const candidate = buildRouteMode(nextDepth, activeDir);
      if (!bindingReason(candidate)) {
        onChange(candidate);
        return;
      }
    }
    if (!parsedRoute) {
      const firstAvailable = ROUTE_DIRECTIONS.map((d) =>
        buildRouteMode(nextDepth, d.id)
      ).find((m) => !bindingReason(m));
      if (firstAvailable) {
        onChange(firstAvailable);
      }
    }
  }

  return (
    <div className="space-y-3 text-xs leading-relaxed">
      {/* Compact Header (shown when readOnly or reset button is enabled) */}
      {(readOnly || !hideResetButton) && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Radio className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
            <span className="text-sm font-semibold text-[var(--ink)]">
              {readOnly ? t("诊断配置预览") : t("高级网络诊断")}
            </span>
            {mode ? (
              <span className="text-xs font-medium text-[var(--brand-ink)]">
                · {t(diagnosticLabels[mode])}
              </span>
            ) : (
              !readOnly && (
                <span className="text-xs text-[var(--muted)]">
                  · {t("普通测试")}
                </span>
              )
            )}
          </div>

          {!readOnly && !hideResetButton && mode && (
            <button
              type="button"
              disabled={disabled}
              onClick={() => onChange("")}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
            >
              <X className="h-3.5 w-3.5" />
              <span>{t("切回普通测试")}</span>
            </button>
          )}
        </div>
      )}

      {/* Compact 2-Axis Route Selector + Single-Row App Diagnostics */}
      {!readOnly && (
        <div className="space-y-3">
          {!backends.length && (
            <div className="flex items-center gap-2 rounded-lg bg-[var(--warn-soft)]/70 px-3 py-2 text-xs text-[var(--ink)]">
              <AlertCircle className="h-3.5 w-3.5 shrink-0 text-[var(--warn)]" />
              <span>{t("请先选择测速后端")}</span>
            </div>
          )}

          {/* Row 1: Path Observation — 2-Axis (Depth × Direction) */}
          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-[var(--muted)]">
                {t("路径观测")}
              </span>

              {/* Axis 1: Depth (Multi-round MTR vs Single-round Quick Trace) */}
              <div
                role="group"
                aria-label={t("深度")}
                className="inline-flex items-center rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/60 p-0.5"
              >
                {(
                  [
                    { id: "mtr", label: t("多轮 MTR") },
                    { id: "trace", label: t("单轮快查") },
                  ] as const
                ).map((opt) => {
                  const selected = activeDepth === opt.id;
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      disabled={disabled}
                      aria-pressed={selected}
                      onClick={() => handleDepthChange(opt.id)}
                      className={`rounded-md px-2.5 py-1 text-[11px] font-medium transition-colors ${
                        selected
                          ? "bg-[var(--surface)] font-semibold text-[var(--ink)] shadow-[var(--shadow-xs)]"
                          : "text-[var(--muted)] hover:text-[var(--ink)]"
                      }`}
                    >
                      {opt.label}
                    </button>
                  );
                })}
              </div>
            </div>

            {/* Axis 2: Direction (Entry / Exit / Both) */}
            <div
              role="group"
              aria-label={t("方向")}
              className="grid grid-cols-3 gap-1.5"
            >
              {ROUTE_DIRECTIONS.map((dir) => {
                const candidate = buildRouteMode(activeDepth, dir.id);
                const selected = mode === candidate;
                const reason = bindingReason(candidate);
                const unavailable = Boolean(reason);
                return (
                  <button
                    key={dir.id}
                    type="button"
                    aria-pressed={selected}
                    data-diagnostic-mode={candidate}
                    data-selected={selected ? "true" : undefined}
                    data-disabled={unavailable ? "true" : undefined}
                    disabled={Boolean(disabled || (unavailable && !selected))}
                    title={
                      unavailable
                        ? reason
                        : t(diagnosticLabels[candidate])
                    }
                    onClick={() => {
                      if (!disabled && !unavailable) {
                        onChange(candidate);
                      }
                    }}
                    className={`inline-flex min-w-0 items-center justify-center gap-1.5 rounded-lg border px-2.5 py-2 text-xs font-medium transition-colors ${
                      unavailable && !selected
                        ? "cursor-not-allowed border-transparent bg-[var(--surface-2)]/50 text-[var(--muted)] opacity-55"
                        : selected
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                          : "border-[var(--line)] bg-[var(--surface-2)]/40 text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                    }`}
                  >
                    {unavailable ? (
                      <Lock className="h-3 w-3 shrink-0 opacity-70" />
                    ) : selected ? (
                      <Check className="h-3 w-3 shrink-0 text-[var(--brand)]" />
                    ) : null}
                    <span className="truncate">{dir.label()}</span>
                  </button>
                );
              })}
            </div>
          </div>

          {/* Row 2: Application Observation — Single Compact 3-Column Row */}
          <div className="space-y-2">
            <span className="block text-xs font-medium text-[var(--muted)]">
              {t("应用观测")}
            </span>
            <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-3">
              {APP_MODES.map((meta) => {
                const selected = mode === meta.mode;
                const rawReason = bindingReason(meta.mode);
                const allowInlineLoadedPick =
                  meta.mode === "loaded" &&
                  !hasDownload &&
                  !hasUpload &&
                  loadedCanPickInline;
                const reason = allowInlineLoadedPick ? "" : rawReason;
                const unavailable = Boolean(reason);
                return (
                  <button
                    key={meta.mode}
                    type="button"
                    aria-pressed={selected}
                    data-diagnostic-mode={meta.mode}
                    data-selected={selected ? "true" : undefined}
                    data-disabled={unavailable ? "true" : undefined}
                    disabled={Boolean(disabled || (unavailable && !selected))}
                    title={unavailable ? reason : meta.desc()}
                    onClick={() => {
                      if (!disabled && !unavailable) {
                        onChange(meta.mode);
                      }
                    }}
                    className={`inline-flex min-w-0 items-center justify-between gap-2 rounded-lg border px-3 py-2 text-left text-xs font-medium transition-colors ${
                      unavailable && !selected
                        ? "cursor-not-allowed border-transparent bg-[var(--surface-2)]/50 text-[var(--muted)] opacity-55"
                        : selected
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                          : "border-[var(--line)] bg-[var(--surface-2)]/40 text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                    }`}
                  >
                    <span className="flex min-w-0 items-center gap-1.5">
                      <span
                        className={
                          selected
                            ? "text-[var(--brand)]"
                            : "text-[var(--muted)]"
                        }
                      >
                        {unavailable ? (
                          <Lock className="h-3 w-3 shrink-0" />
                        ) : (
                          meta.icon
                        )}
                      </span>
                      <span className="truncate">
                        {t(diagnosticLabels[meta.mode])}
                      </span>
                    </span>
                    {selected && (
                      <Check className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
                    )}
                  </button>
                );
              })}
            </div>
          </div>

          {mode && (
            <p className="text-xs text-[var(--muted)]">
              {activeModeHint(mode)}
            </p>
          )}
        </div>
      )}

      {/* Inline Bandwidth Direction Toggles for Loaded Latency Mode */}
      {!readOnly &&
        mode === "loaded" &&
        loadedDirectionControls &&
        (loadedDirectionControls.download || loadedDirectionControls.upload) && (
          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] pt-2.5 text-xs">
            <span className="font-medium text-[var(--ink-2)]">
              {t("负载方向")}
            </span>
            <div className="flex flex-wrap items-center gap-1.5">
              {loadedDirectionControls.download && (
                <button
                  type="button"
                  role="checkbox"
                  aria-checked={loadedDirectionControls.download.checked}
                  disabled={Boolean(
                    disabled || loadedDirectionControls.download.disabled
                  )}
                  title={loadedDirectionControls.download.title}
                  onClick={loadedDirectionControls.download.onToggle}
                  className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                    loadedDirectionControls.download.checked
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] bg-[var(--surface-2)]/45 text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                  } ${
                    loadedDirectionControls.download.disabled
                      ? "cursor-not-allowed opacity-50"
                      : ""
                  }`}
                >
                  {loadedDirectionControls.download.checked && (
                    <Check className="h-3 w-3" />
                  )}
                  <span>{loadedDirectionControls.download.label}</span>
                </button>
              )}
              {loadedDirectionControls.upload && (
                <button
                  type="button"
                  role="checkbox"
                  aria-checked={loadedDirectionControls.upload.checked}
                  disabled={Boolean(
                    disabled || loadedDirectionControls.upload.disabled
                  )}
                  title={loadedDirectionControls.upload.title}
                  onClick={loadedDirectionControls.upload.onToggle}
                  className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                    loadedDirectionControls.upload.checked
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] bg-[var(--surface-2)]/45 text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                  } ${
                    loadedDirectionControls.upload.disabled
                      ? "cursor-not-allowed opacity-50"
                      : ""
                  }`}
                >
                  {loadedDirectionControls.upload.checked && (
                    <Check className="h-3 w-3" />
                  )}
                  <span>{loadedDirectionControls.upload.label}</span>
                </button>
              )}
            </div>
          </div>
        )}

      {/* 409 Config Conflict Highlight */}
      {configChangedNotice && (
        <div
          role="status"
          className="flex items-start gap-2 rounded-lg bg-[var(--warn-soft)]/70 p-2.5 text-xs text-[var(--ink)]"
        >
          <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--warn)]" />
          <div className="min-w-0 space-y-0.5">
            <div className="font-semibold text-[var(--warn)]">
              {t("诊断配置已更新，请核对最新条件后重新确认")}
            </div>
            <p className="break-words text-xs text-[var(--ink-2)]">
              {configChangedNotice}
            </p>
          </div>
        </div>
      )}

      {/* Active Mode Error Alert */}
      {error && (
        <div
          role="alert"
          className="flex items-start gap-2 rounded-lg bg-[var(--bad-soft)]/70 p-2.5 text-xs font-medium text-[var(--bad)]"
        >
          <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span className="min-w-0 break-words">{error}</span>
        </div>
      )}

      {/* Crisp Inline Backend Scope & Budget Metadata (no decorative diagrams or nested cards) */}
      {mode && visibleBackends.length > 0 && (
        <div className="divide-y divide-[var(--line)] border-t border-[var(--line)] pt-2 tabular-nums">
          {visibleBackends.map((b) => {
            const o = b.diagnostics!;
            const rounds = isTrace ? 1 : o.rounds;
            const budget = diagnosticBudget(o, params);
            const name = b.name || b.id;
            const overNodeLimit = count !== undefined && count > o.max_nodes;
            const protoText = `IPv${o.family} ${(o.protocol || "—").toUpperCase()}${
              o.port ? "/" + o.port : ""
            }`;
            const maxHopProbes =
              count !== undefined
                ? count * sides.length * rounds * o.hops
                : sides.length * rounds * o.hops;

            const pathParts: string[] = [];
            if (sides.includes("entry")) {
              pathParts.push(`${t("入口")} ${name} → ${t("授权节点入口")}`);
            }
            if (sides.includes("exit")) {
              pathParts.push(
                `${t("出口")} ${t("绑定的出口探针")} → ${o.target || t("预设目标")}`
              );
            }
            if (sides.length === 0) {
              pathParts.push(
                `${name} → ${t("目标代理节点")}`
              );
            }

            const metaParts: string[] = [];
            if (sides.length > 0) {
              metaParts.push(protoText);
              metaParts.push(
                t("{0} 轮 × {1} 跳 · {2} 秒", rounds, o.hops, o.timeout_seconds)
              );
              metaParts.push(
                count !== undefined
                  ? t("{0} 个节点 · 最多 {1} 次逐跳观测", count, maxHopProbes)
                  : t("单节点最多 {0} 次逐跳观测", maxHopProbes)
              );
            } else {
              metaParts.push(
                mode === "http_timing"
                  ? t("HTTP 请求 ≤ {0} 次 · 记录首次耗时", budget.samples ?? "—")
                  : mode === "loaded"
                    ? t("空闲和各方向握手 ≤ {0} 次", budget.samples ?? "—")
                    : t("每节点最多 {0} 次握手。", budget.samples ?? "—")
              );
              metaParts.push(
                t(
                  "单次超时 {0} 秒，每项限时 {1} 秒",
                  budget.single ?? "—",
                  budget.timeout ?? "—"
                )
              );
              if (mode === "loaded") {
                if (hasDownload) {
                  metaParts.push(t("下载 {0} 秒", budget.download ?? "—"));
                }
                if (hasUpload) {
                  metaParts.push(t("上传 {0} 秒", budget.upload ?? "—"));
                }
              }
            }

            return (
              <div key={b.id} className="space-y-0.5 py-2 first:pt-1 last:pb-0">
                <div className="flex flex-wrap items-baseline justify-between gap-2">
                  <span className="min-w-0 truncate font-medium text-[var(--ink-2)]">
                    {pathParts.join(" · ")}
                  </span>
                  <span
                    className={`shrink-0 text-[11px] font-medium ${
                      overNodeLimit ? "text-[var(--bad)]" : "text-[var(--muted)]"
                    }`}
                  >
                    {count !== undefined
                      ? t("已选 {0} / 最多 {1} 个节点", count, o.max_nodes)
                      : t("最多 {0} 个节点", o.max_nodes)}
                  </span>
                </div>
                <div className="text-[11px] text-[var(--muted)]">
                  {metaParts.join(" · ")}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
