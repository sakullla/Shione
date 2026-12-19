import React, { useRef, useState } from "react";
import { DiagnosticPicker } from "@/components/DiagnosticPicker";
import { t } from "@/i18n";
import { ApiError, apiPost } from "@/lib/api";
import { navigateTo } from "@/lib/router";
import { modes, diagnosticVersions, type DiagnosticBudget, diagnosticBlock, type DiagnosticBackend, type DiagnosticMode } from "@/lib/diagnostics";

export function NodeDiagnosticLaunch({ task, node, items, backends, group, params, refresh, initialMode }: {
  initialMode?: DiagnosticMode;
  params?: DiagnosticBudget; refresh: () => Promise<void>;
  task: string; node: string; items: string[]; backends: DiagnosticBackend[]; group: boolean;
}) {
  const [mode, setMode] = useState<DiagnosticMode>(initialMode && modes.some(value => value === initialMode) ? initialMode : "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const lock = useRef(false);
  const blocked = diagnosticBlock(mode, backends, items, 1);
  async function start() {
    if (lock.current || blocked || !mode) return;
    lock.current = true;
    setBusy(true);
    setError("");
    try {
      const response = await apiPost<{task_id: string}>(
        "/v1/tasks/" + encodeURIComponent(task) + "/retest", { node_id: node, diagnostic: mode, diagnostic_versions: diagnosticVersions(backends) });
      navigateTo("task/" + encodeURIComponent(response.task_id) + "?from=" + encodeURIComponent(task));
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        await refresh().catch(() => {});
        setError(t("诊断配置已变化，请核对最新设置后重新确认。"));
        return;
      }
      setError(e instanceof Error ? e.message : t("无法开始诊断，请核对权限及后端状态。"));
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }
  return (
    <div>
      {initialMode && <p className="px-4 pb-2 text-xs text-[var(--ink-2)]">{t("将使用原报告中的节点快照。请核对当前分段、目标和开销。")}</p>}
      <DiagnosticPicker backends={backends} mode={mode} count={1} params={params} items={items} disabled={busy}
        onChange={value => { setMode(value); setError(""); }} />
      {mode && (
        <div className="space-y-2 px-4 text-xs">
          <p>{group ? t("本群额度") : t("个人额度")} · {t("仅此节点，沿用原报告全部后端。将创建新任务。")}</p>
          {error && <p role="alert" className="text-[var(--bad)]">{error}</p>}
          <button type="button" disabled={Boolean(blocked || busy)} onClick={start}
            className="btn-primary w-full rounded-lg px-3 py-2">{busy ? t("正在提交…") : t("开始诊断")}</button>
        </div>
      )}
    </div>
  );
}
