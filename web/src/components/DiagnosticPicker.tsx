import React from "react";
import {
  Activity,
  AlertCircle,
  AlertTriangle,
  ArrowRight,
  ArrowRightLeft,
  ArrowUpRight,
  Check,
  Clock,
  Gauge,
  Globe,
  Lock,
  Radio,
  Route,
  Server,
  X,
  Zap,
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
  /** Compact 2-column card grid suitable for drawers and narrow panels */
  compact?: boolean;
  /** Inline download/upload bandwidth direction controls for loaded latency mode */
  loadedDirectionControls?: {
    download?: LoadedDirectionControl;
    upload?: LoadedDirectionControl;
  };
  /** Hide the internal reset button when parent provides a dedicated mode switcher */
  hideResetButton?: boolean;
}

interface ModeCardMeta {
  mode: Exclude<DiagnosticMode, "">;
  tag: () => string;
  desc: () => string;
  icon: React.ReactNode;
}

const ROUTE_MODE_CARDS: readonly ModeCardMeta[] = [
  {
    mode: "mtr_entry",
    tag: () => "MTR",
    desc: () => t("多轮探测后端至节点入口的逐跳延迟与丢包"),
    icon: <Route className="h-3.5 w-3.5" />,
  },
  {
    mode: "mtr_exit",
    tag: () => "MTR",
    desc: () => t("多轮探测出口探针至预设目标的逐跳表现"),
    icon: <Globe className="h-3.5 w-3.5" />,
  },
  {
    mode: "mtr_both",
    tag: () => "MTR",
    desc: () => t("同时对照入口段与出口段的多轮逐跳路由"),
    icon: <ArrowRightLeft className="h-3.5 w-3.5" />,
  },
  {
    mode: "trace_entry",
    tag: () => t("单轮"),
    desc: () => t("单轮快速快照后端至节点入口的当前路径"),
    icon: <Zap className="h-3.5 w-3.5" />,
  },
  {
    mode: "trace_exit",
    tag: () => t("单轮"),
    desc: () => t("单轮快速快照出口探针至目标的当前路径"),
    icon: <Zap className="h-3.5 w-3.5" />,
  },
  {
    mode: "trace_both",
    tag: () => t("单轮"),
    desc: () => t("单轮快速对照入口与出口两段当前路由"),
    icon: <Zap className="h-3.5 w-3.5" />,
  },
];

const APP_MODE_CARDS: readonly ModeCardMeta[] = [
  {
    mode: "stability",
    tag: () => t("握手"),
    desc: () => t("连续握手采样，观测中位数、P95 与相邻抖动"),
    icon: <Activity className="h-3.5 w-3.5" />,
  },
  {
    mode: "loaded",
    tag: () => t("带载"),
    desc: () => t("对比空闲与下载或上传期间的延迟增量"),
    icon: <Gauge className="h-3.5 w-3.5" />,
  },
  {
    mode: "http_timing",
    tag: () => "HTTP",
    desc: () => t("拆解 DNS、建连、TLS 与首字节等待耗时"),
    icon: <Clock className="h-3.5 w-3.5" />,
  },
];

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
  const error = diagnosticBlock(mode, backends, items, count);
  const sides = routeSides(mode);
  const isTrace = mode.startsWith("trace_");
  const upgradeMode = isTrace
    ? (mode.replace("trace_", "mtr_") as DiagnosticMode)
    : "";
  const bindingReason = (candidate: DiagnosticMode) =>
    diagnosticBlock(candidate, backends, items);
  const upgradeBlocked = upgradeMode ? bindingReason(upgradeMode) : "";

  const visibleBackends = backends.filter(
    (b) => Boolean(b.diagnostics && !b.diagnostics.unavailable && b.state !== "offline")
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

  const cardGridClass = "grid grid-cols-1 gap-2 sm:grid-cols-2";

  function renderModeCard(meta: ModeCardMeta) {
    const selected = mode === meta.mode;
    const rawReason = bindingReason(meta.mode);
    const allowInlineLoadedPick =
      meta.mode === "loaded" &&
      !hasDownload &&
      !hasUpload &&
      loadedCanPickInline;
    const reason = allowInlineLoadedPick ? "" : rawReason;
    const isUnavailable = Boolean(reason);
    const cardDisabled = Boolean(disabled || (isUnavailable && !selected));

    return (
      <button
        key={meta.mode}
        type="button"
        aria-pressed={selected}
        data-diagnostic-mode={meta.mode}
        data-selected={selected ? "true" : undefined}
        data-disabled={isUnavailable ? "true" : undefined}
        disabled={cardDisabled}
        title={isUnavailable ? reason : meta.desc()}
        onClick={() => {
          if (!disabled && !isUnavailable) {
            onChange(meta.mode);
          }
        }}
        className="diag-mode-card group flex min-w-0 flex-col justify-between gap-1.5 rounded-xl px-3.5 py-2.5 text-left"
      >
        <div className="flex items-center justify-between gap-2">
          <span className="flex min-w-0 items-center gap-1.5">
            <span
              className={`shrink-0 ${
                selected
                  ? "text-[var(--brand)]"
                  : isUnavailable
                    ? "text-[var(--muted)]"
                    : "text-[var(--ink-2)]"
              }`}
            >
              {meta.icon}
            </span>
            <span className="truncate text-xs font-semibold text-[var(--ink)]">
              {t(diagnosticLabels[meta.mode])}
            </span>
          </span>
          <span className="flex shrink-0 items-center gap-1.5">
            <span
              className={`rounded-md px-1.5 py-0.5 text-[11px] font-medium leading-none ${
                selected
                  ? "bg-[var(--brand)] text-[var(--brand-on)]"
                  : "bg-[var(--surface-2)] text-[var(--muted)]"
              }`}
            >
              {meta.tag()}
            </span>
            {selected && <Check className="h-3.5 w-3.5 text-[var(--brand)]" />}
          </span>
        </div>

        {isUnavailable ? (
          <div className="flex items-start gap-1.5 text-xs leading-relaxed text-[var(--muted)]">
            <Lock className="mt-0.5 h-3 w-3 shrink-0 opacity-75" />
            <span className="min-w-0 break-words">{reason}</span>
          </div>
        ) : (
          <p className="break-words text-xs leading-relaxed text-[var(--muted)]">
            {meta.desc()}
          </p>
        )}
      </button>
    );
  }

  return (
    <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-3.5 text-xs leading-relaxed sm:p-4">
      {/* Header Row */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Radio className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
          <span className="text-sm font-semibold text-[var(--ink)]">
            {readOnly ? t("诊断配置预览") : t("高级网络诊断")}
          </span>
          {mode ? (
            <span className="inline-flex items-center rounded-md bg-[var(--brand-soft)] px-2 py-0.5 text-xs font-semibold text-[var(--brand-ink)]">
              {t(diagnosticLabels[mode])}
            </span>
          ) : (
            !readOnly && (
              <span className="text-xs text-[var(--muted)]">
                {t("普通测试")}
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

      {/* Mode Selection Groups */}
      {!readOnly && (
        <div className="mt-3.5 space-y-3.5">
          {!backends.length && (
            <div className="flex items-center gap-2 rounded-lg border border-[var(--warn-line)] bg-[var(--warn-soft)]/70 px-3 py-2 text-xs text-[var(--ink)]">
              <AlertCircle className="h-3.5 w-3.5 shrink-0 text-[var(--warn)]" />
              <span>{t("请先选择测速后端")}</span>
            </div>
          )}

          {/* Group 1: Path Observation */}
          <div className="space-y-2">
            <div className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5">
              <span className="text-xs font-semibold text-[var(--ink-2)]">
                {t("路径观测")}
              </span>
              <span className="text-xs text-[var(--muted)]">
                {t("定位路由绕行、中间跳丢包与出入口链路")}
              </span>
            </div>
            <div className={cardGridClass}>
              {ROUTE_MODE_CARDS.map(renderModeCard)}
            </div>
          </div>

          {/* Group 2: Application Observation */}
          <div className="space-y-2">
            <div className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5">
              <span className="text-xs font-semibold text-[var(--ink-2)]">
                {t("应用观测")}
              </span>
              <span className="text-xs text-[var(--muted)]">
                {t("评估经代理延迟抖动、带载膨胀与 HTTP 首字节阶段")}
              </span>
            </div>
            <div className={cardGridClass}>
              {APP_MODE_CARDS.map(renderModeCard)}
            </div>
          </div>
        </div>
      )}

      {/* Inline Bandwidth Direction Toggles for Loaded Latency Mode */}
      {!readOnly &&
        mode === "loaded" &&
        loadedDirectionControls &&
        (loadedDirectionControls.download || loadedDirectionControls.upload) && (
          <div className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface)] px-3.5 py-2.5 text-xs">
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
                      : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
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
                      : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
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
          className="mt-3 flex items-start gap-2 rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/70 p-3 text-xs text-[var(--ink)]"
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-[var(--warn)]" />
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
          className="mt-3 flex items-start gap-2 rounded-xl border border-[var(--bad-line)] bg-[var(--bad-soft)]/70 p-3 text-xs font-medium text-[var(--bad)]"
        >
          <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
          <span className="min-w-0 break-words">{error}</span>
        </div>
      )}

      {/* Quick Trace -> Multi-round MTR Upgrade Callout */}
      {isTrace && !readOnly && upgradeMode && (
        <div className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface)] px-3.5 py-2.5">
          <div className="min-w-0 flex-1 text-xs text-[var(--ink-2)]">
            {t("当前为单轮快速跟踪；如需统计丢包率与多轮延迟区间，可一键切换为多轮 MTR。")}
          </div>
          <button
            type="button"
            disabled={Boolean(disabled || upgradeBlocked)}
            onClick={() => onChange(upgradeMode)}
            className="btn-secondary inline-flex shrink-0 items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-semibold text-[var(--brand-ink)]"
          >
            <ArrowUpRight className="h-3.5 w-3.5" />
            <span>{t("切换为多轮 MTR")}</span>
          </button>
        </div>
      )}

      {/* Link & Budget Preview Cards */}
      {mode && (
        <div className="mt-3 space-y-2.5">
          {!readOnly && (
            <p className="text-xs text-[var(--muted)]">
              {mode === "loaded"
                ? t("按所选方向测速并计入流量，不会自动添加未勾选的带宽测试。")
                : t("本次仅运行所选高级诊断，不运行其余普通测速项。")}
            </p>
          )}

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

            return (
              <div
                key={b.id}
                className="space-y-2.5 rounded-xl border border-[var(--line)] bg-[var(--surface)] p-3.5 tabular-nums"
              >
                {/* Backend Header */}
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <Server className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
                    <strong className="truncate text-xs font-semibold text-[var(--ink)]">
                      {name}
                    </strong>
                  </div>
                  <span
                    className={`inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium ${
                      overNodeLimit
                        ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                        : "bg-[var(--surface-2)] text-[var(--ink-2)]"
                    }`}
                  >
                    {count !== undefined
                      ? t("已选 {0} / 最多 {1} 个节点", count, o.max_nodes)
                      : t("最多 {0} 个节点", o.max_nodes)}
                  </span>
                </div>

                {/* Origin -> Destination Route Diagram */}
                {sides.length > 0 ? (
                  <div className="space-y-1.5">
                    {sides.includes("entry") && (
                      <div className="flex flex-wrap items-center gap-1.5 rounded-lg bg-[var(--surface-2)]/55 px-2.5 py-1.5 text-xs">
                        <span className="rounded-md bg-[var(--brand-soft)] px-1.5 py-0.5 text-[11px] font-semibold text-[var(--brand-ink)]">
                          {t("入口线路")}
                        </span>
                        <span className="break-all font-medium text-[var(--ink)]">
                          {name}
                        </span>
                        <ArrowRight className="h-3 w-3 shrink-0 text-[var(--brand)]" />
                        <span className="font-medium text-[var(--ink)]">
                          {t("授权节点入口")}
                        </span>
                      </div>
                    )}
                    {sides.includes("exit") && (
                      <div className="flex flex-wrap items-center gap-1.5 rounded-lg bg-[var(--surface-2)]/55 px-2.5 py-1.5 text-xs">
                        <span className="rounded-md bg-[var(--info-soft)] px-1.5 py-0.5 text-[11px] font-semibold text-[var(--info)]">
                          {t("出口线路")}
                        </span>
                        <span className="font-medium text-[var(--ink)]">
                          {t("绑定的出口探针")}
                        </span>
                        <ArrowRight className="h-3 w-3 shrink-0 text-[var(--brand)]" />
                        <span className="break-all font-medium text-[var(--ink)]">
                          {o.target || t("预设目标")}
                        </span>
                      </div>
                    )}
                  </div>
                ) : (
                  <div className="flex flex-wrap items-center gap-1.5 rounded-lg bg-[var(--surface-2)]/55 px-2.5 py-1.5 text-xs">
                    <span className="rounded-md bg-[var(--brand-soft)] px-1.5 py-0.5 text-[11px] font-semibold text-[var(--brand-ink)]">
                      {t("经代理观测")}
                    </span>
                    <span className="break-all font-medium text-[var(--ink)]">
                      {name}
                    </span>
                    <ArrowRight className="h-3 w-3 shrink-0 text-[var(--brand)]" />
                    <span className="font-medium text-[var(--ink)]">
                      {t("目标代理节点")}
                    </span>
                    <ArrowRight className="h-3 w-3 shrink-0 text-[var(--brand)]" />
                    <span className="font-medium text-[var(--ink)]">
                      {mode === "http_timing"
                        ? t("HTTP 分段观测")
                        : mode === "loaded"
                          ? t("空闲与带载延迟")
                          : t("握手稳定性采样")}
                    </span>
                  </div>
                )}

                {/* Budget & Constraints Strip */}
                {sides.length > 0 ? (
                  <div className="grid grid-cols-1 gap-2 border-t border-[var(--line)] pt-2.5 sm:grid-cols-3">
                    <div>
                      <div className="text-[11px] text-[var(--muted)]">
                        {t("协议与地址族")}
                      </div>
                      <div className="mt-0.5 font-mono text-xs font-semibold text-[var(--ink)]">
                        {protoText}
                      </div>
                    </div>
                    <div>
                      <div className="text-[11px] text-[var(--muted)]">
                        {t("轮次 × 跳数 × 超时")}
                      </div>
                      <div className="mt-0.5 text-xs font-semibold text-[var(--ink)]">
                        {t("{0} 轮 × {1} 跳 · {2} 秒", rounds, o.hops, o.timeout_seconds)}
                      </div>
                    </div>
                    <div>
                      <div className="text-[11px] text-[var(--muted)]">
                        {t("预计观测开销")}
                      </div>
                      <div className="mt-0.5 text-xs font-semibold text-[var(--ink)]">
                        {count !== undefined
                          ? t("{0} 个节点 · 最多 {1} 次逐跳观测", count, maxHopProbes)
                          : t("单节点最多 {0} 次逐跳观测", maxHopProbes)}
                      </div>
                    </div>
                  </div>
                ) : (
                  <div className="grid grid-cols-1 gap-2 border-t border-[var(--line)] pt-2.5 sm:grid-cols-3">
                    <div>
                      <div className="text-[11px] text-[var(--muted)]">
                        {t("采样预算")}
                      </div>
                      <div className="mt-0.5 text-xs font-semibold text-[var(--ink)]">
                        {mode === "http_timing"
                          ? t("HTTP 请求 ≤ {0} 次 · 记录首次耗时", budget.samples ?? "—")
                          : mode === "loaded"
                            ? t("空闲和各方向握手 ≤ {0} 次", budget.samples ?? "—")
                            : t("每节点最多 {0} 次握手。", budget.samples ?? "—")}
                      </div>
                    </div>
                    <div>
                      <div className="text-[11px] text-[var(--muted)]">
                        {t("超时限制")}
                      </div>
                      <div className="mt-0.5 text-xs font-semibold text-[var(--ink)]">
                        {t("单次超时 {0} 秒，每项限时 {1} 秒", budget.single ?? "—", budget.timeout ?? "—")}
                      </div>
                    </div>
                    <div>
                      <div className="text-[11px] text-[var(--muted)]">
                        {mode === "loaded" ? t("带宽负载方向") : t("节点上限")}
                      </div>
                      <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
                        {mode === "loaded" ? (
                          hasDownload || hasUpload ? (
                            <>
                              {hasDownload && (
                                <span className="rounded-md bg-[var(--ok-soft)] px-1.5 py-0.5 text-[11px] text-[var(--ok)]">
                                  {t("下载 {0} 秒", budget.download ?? "—")}
                                </span>
                              )}
                              {hasUpload && (
                                <span className="rounded-md bg-[var(--info-soft)] px-1.5 py-0.5 text-[11px] text-[var(--info)]">
                                  {t("上传 {0} 秒", budget.upload ?? "—")}
                                </span>
                              )}
                            </>
                          ) : (
                            <span className="text-[var(--bad)]">
                              {t("请先手动勾选下载或上传")}
                            </span>
                          )
                        ) : count !== undefined ? (
                          t("已选 {0} / 最多 {1} 个节点", count, o.max_nodes)
                        ) : (
                          t("最多 {0} 个节点", o.max_nodes)
                        )}
                      </div>
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
