import React from "react";
import { t } from "@/i18n";
import {
  diagnosticBlock, diagnosticBudget, diagnosticLabels, diagnosticReason, modes, routeSides,
  type DiagnosticBudget, type DiagnosticMode, type DiagnosticBackend,
} from "@/lib/diagnostics";

interface PickerProps {
  backends: DiagnosticBackend[];
  items: string[];
  mode: DiagnosticMode;
  onChange: (mode: DiagnosticMode) => void;
  count?: number;
  params?: DiagnosticBudget;
  disabled?: boolean;
  readOnly?: boolean;
}

export function DiagnosticPicker({ backends, items, mode, onChange, count, params, disabled, readOnly }: PickerProps) {
  const error = diagnosticBlock(mode, backends, items, count);
  const sides = routeSides(mode);
  const isTrace = mode.startsWith("trace_");
  const binding = (item: DiagnosticMode) => diagnosticBlock(item, backends, items);
  return (
    <details open={mode ? true : undefined} className="border-t border-[var(--line)] px-4 py-3 text-xs leading-relaxed">
      <summary className="cursor-pointer font-semibold text-[var(--brand-ink)]">
        {t("高级测试")} · {mode ? t(diagnosticLabels[mode]) : t("未选择")}
      </summary>
      <div className="mt-3 space-y-3">
        {!readOnly && <>
        <p className="text-[var(--muted)]">{t("仅本次使用所选诊断，替代常规项目。负载延迟仅沿用已选的带宽方向。")}</p>
        <select className="field-input" aria-label={t("高级测试")} disabled={disabled} value={mode}
          onChange={e => onChange(e.target.value as DiagnosticMode)}>
          <option value="">{t("普通测试")}</option>
          {modes.map(m => (
            <option key={m} value={m} disabled={Boolean(binding(m))}>
              {t(diagnosticLabels[m])}{binding(m) ? " · " + binding(m) : ""}
            </option>
          ))}
        </select>
        </>}
        {!backends.length && <p>{t("请先选择测速后端")}</p>}
        {backends.map(b => {
          const o = b.diagnostics;
          const rounds = isTrace ? 1 : o?.rounds;
          const budget = o && diagnosticBudget(o, params);
          return (
            <div key={b.id} className="space-y-1 break-words rounded-xl bg-[var(--surface-2)] p-3">
              <strong>{b.name || b.id}</strong>
              {!o || o.unavailable || b.state === "offline" ? (
                <p>{diagnosticBlock("stability", [b], items)}</p>
              ) : (
                <>
                  {(!mode || sides.includes("entry")) && <p>{t("入口线路")} · {b.name || b.id} → {t("授权节点入口")}
                    {!o.entry && " · " + diagnosticReason(o.entry_reason)}</p>}
                  {(!mode || sides.includes("exit")) && <p>{t("出口线路")} · {t("绑定的出口探针")} → {o.target || t("预设目标")}
                    {!o.exit && " · " + diagnosticReason(o.exit_reason)}</p>}
                  {(!mode || sides.length > 0) && (
                    <p>IPv{o.family} · {o.protocol?.toUpperCase()}{o.port ? " " + o.port : ""} · {t("每段 {0} 轮，最多 {1} 跳，超时 {2} 秒", rounds ?? 0, o.hops, o.timeout_seconds)}</p>
                  )}
                  {sides.length > 0 && count !== undefined && (
                    <p>{t("{0} 个节点 · 每节点 {1} 段 · 最多 {2} 次逐跳观测", count, sides.length, count * sides.length * (rounds ?? 0) * o.hops)}</p>
                  )}
                  {(!mode || !sides.length) && <p>{t("应用测试")} · {b.name || b.id} → {t("经所选节点访问受控服务")}</p>}
                  {mode && !sides.length && budget && (
                    <>
                      <p>{mode === "http_timing"
                        ? t("每节点最多 {0} 次 HTTP 请求，仅首次记录分段耗时。", budget.samples ?? "—")
                        : mode === "loaded"
                          ? t("每节点空闲和每个传输方向各最多 {0} 次握手。", budget.samples ?? "—")
                          : t("每节点最多 {0} 次握手。", budget.samples ?? "—")}</p>
                      <p>{t("单次超时 {0} 秒，每项限时 {1} 秒", budget.single ?? "—", budget.timeout ?? "—")}</p>
                      {mode === "loaded" && <p className="flex flex-wrap gap-x-2">
                        {items.includes("bandwidth.download") && <span>{t("下载 {0} 秒", budget.download ?? "—")}</span>}
                        {items.includes("bandwidth.upload") && <span>{t("上传 {0} 秒", budget.upload ?? "—")}</span>}
                      </p>}
                    </>
                  )}
                  <p>{t("最多 {0} 个节点", o.max_nodes)}</p>
                </>
              )}
            </div>
          );
        })}
        {mode === "stability" && <p>{t("按后端延迟采样配置重复握手，统计中位数、P95 和相邻样本波动。")}</p>}
        {mode === "loaded" && <p>{t("按所选带宽测试计入流量，仅在传输有进展时采样。")} {items.includes("bandwidth.download") && t("下载")} {items.includes("bandwidth.upload") && t("上传")}</p>}
        {isTrace && !readOnly && <button className="btn-secondary rounded-lg px-3 py-2" type="button" disabled={disabled}
          onClick={() => onChange(mode.replace("trace_", "mtr_") as DiagnosticMode)}>{t("切换为多轮 MTR")}</button>}
        {error && <p role="alert" className="text-[var(--bad)]">{error}</p>}
      </div>
    </details>
  );
}
