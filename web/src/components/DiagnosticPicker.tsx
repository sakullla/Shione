import React from "react";
import { t } from "@/i18n";
import {
  diagnosticBlock, diagnosticBudget, diagnosticLabels, modes, routeSides,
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
  const groups = [
    { name: "MTR", options: modes.filter(m => m.startsWith("mtr_")) },
    { name: t("路由快照"), options: modes.filter(m => m.startsWith("trace_")) },
    { name: t("应用测试"), options: modes.filter(m => !routeSides(m).length) },
  ];
  return (
    <details open={mode ? true : undefined} className="border-t border-[var(--line)] px-4 py-3 text-xs leading-relaxed">
      <summary className="cursor-pointer font-semibold text-[var(--brand-ink)]">
        {t(readOnly ? "测试参数" : "高级测试")}
        {mode && !readOnly && <span className="diagnostic-collapsed ml-2 font-normal text-[var(--muted)]">{t(diagnosticLabels[mode])}</span>}
      </summary>
      <div className="mt-2.5 space-y-3">
        {!readOnly && (
          <select className="field-input" aria-label={t("高级测试")} disabled={disabled} value={mode}
            onChange={e => onChange(e.target.value as DiagnosticMode)}>
            <option value="">{t("普通测试")}</option>
            {groups.map(g => <optgroup key={g.name} label={g.name}>
              {g.options.map(m => {
                const reason = binding(m);
                return <option key={m} value={m} disabled={Boolean(reason)}>
                  {t(diagnosticLabels[m])}{reason && " · " + reason}
                </option>;
              })}
            </optgroup>)}
          </select>
        )}
        {!mode && !backends.length && <p>{t("请先选择测速后端")}</p>}
        {error && <p role="alert" className="text-[var(--bad)]">{error}</p>}
        {mode && !readOnly && <p className="text-[var(--muted)]">
          {t(mode === "loaded" ? "按所选方向测速并计入流量。" : "本次仅运行所选诊断。")}
        </p>}
        {mode && backends.map(b => {
          const o = b.diagnostics;
          if (!o || o.unavailable || b.state === "offline") return null;
          const rounds = isTrace ? 1 : o.rounds;
          const budget = diagnosticBudget(o, params);
          const name = b.name || b.id;
          return (
            <div key={b.id} className="space-y-1.5 break-words tabular-nums">
              <div className="flex flex-wrap justify-between gap-x-2 text-[var(--ink)]">
                <strong>{name}</strong>
                <span className="text-[var(--muted)]">{t("最多 {0} 个节点", o.max_nodes)}</span>
              </div>
              {sides.length > 0 ? <>
                {sides.includes("entry") && <p>{t("入口线路")}　{name} → {t("授权节点入口")}</p>}
                {sides.includes("exit") && <p>{t("出口线路")}　{t("绑定的出口探针")} → {o.target || t("预设目标")}</p>}
                <p className="text-[var(--muted)]">IPv{o.family} {o.protocol?.toUpperCase()}{o.port ? "/" + o.port : ""} · {t("{0} 轮 × {1} 跳 · {2} 秒", rounds, o.hops, o.timeout_seconds)}</p>
                {count !== undefined && <p>{t("{0} 个节点 · 最多 {1} 次逐跳观测", count, count * sides.length * rounds * o.hops)}</p>}
              </> : <>
                <p>{mode === "http_timing" ? t("HTTP 请求 ≤ {0} 次 · 记录首次耗时", budget.samples ?? "—")
                  : mode === "loaded" ? t("空闲和各方向握手 ≤ {0} 次", budget.samples ?? "—")
                  : t("每节点最多 {0} 次握手。", budget.samples ?? "—")}</p>
                {mode === "loaded" && <p className="flex flex-wrap gap-x-2">
                  {items.includes("bandwidth.download") && <span>{t("下载 {0} 秒", budget.download ?? "—")}</span>}
                  {items.includes("bandwidth.upload") && <span>{t("上传 {0} 秒", budget.upload ?? "—")}</span>}
                </p>}
                <p className="text-[var(--muted)]">{t("单次超时 {0} 秒，每项限时 {1} 秒", budget.single ?? "—", budget.timeout ?? "—")}</p>
              </>}
            </div>
          );
        })}
        {isTrace && !readOnly && <button className="btn-secondary rounded-lg px-3 py-2" type="button" disabled={disabled}
          onClick={() => onChange(mode.replace("trace_", "mtr_") as DiagnosticMode)}>{t("切换为多轮 MTR")}</button>}
      </div>
    </details>
  );
}
