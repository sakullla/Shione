import React, { useEffect, useRef, useState } from "react";
import { AlertCircle, Loader2, Play, ShieldCheck } from "lucide-react";
import { DiagnosticPicker } from "@/components/DiagnosticPicker";
import { t } from "@/i18n";
import { ApiError, apiPost } from "@/lib/api";
import {
  diagnosticBlock,
  diagnosticVersions,
  modes,
  type DiagnosticBackend,
  type DiagnosticBudget,
  type DiagnosticMode,
} from "@/lib/diagnostics";
import { describeDiagnosticOfferDiff } from "@/lib/inviteSync";
import { navigateTo } from "@/lib/router";

export function NodeDiagnosticLaunch({
  task,
  node,
  items,
  backends,
  group,
  params,
  refresh,
  initialMode,
}: {
  initialMode?: DiagnosticMode;
  params?: DiagnosticBudget;
  refresh: () => Promise<void>;
  task: string;
  node: string;
  items: string[];
  backends: DiagnosticBackend[];
  group: boolean;
}) {
  const [mode, setMode] = useState<DiagnosticMode>(
    initialMode && modes.some((value) => value === initialMode) ? initialMode : ""
  );
  const [error, setError] = useState("");
  const [conflictNotice, setConflictNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const lock = useRef(false);
  const conflictSnapshotRef = useRef<DiagnosticBackend[] | null>(null);

  useEffect(() => {
    if (!conflictSnapshotRef.current) return;
    const diff = describeDiagnosticOfferDiff(conflictSnapshotRef.current, backends);
    conflictSnapshotRef.current = null;
    if (diff) {
      setConflictNotice(diff);
    }
  }, [backends]);

  if (!initialMode && !backends.some((b) => b.diagnostics && !b.diagnostics.unavailable)) {
    return null;
  }

  const blocked = diagnosticBlock(mode, backends, items, 1);

  async function start() {
    if (lock.current || blocked || !mode) return;
    lock.current = true;
    setBusy(true);
    setError("");
    setConflictNotice("");
    try {
      const response = await apiPost<{ task_id: string }>(
        "/v1/tasks/" + encodeURIComponent(task) + "/retest",
        {
          node_id: node,
          diagnostic: mode,
          diagnostic_versions: diagnosticVersions(backends),
        }
      );
      navigateTo(
        "task/" +
          encodeURIComponent(response.task_id) +
          "?from=" +
          encodeURIComponent(task)
      );
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        conflictSnapshotRef.current = backends.map((b) => ({
          ...b,
          diagnostics: b.diagnostics ? { ...b.diagnostics } : undefined,
        }));
        await refresh().catch(() => {});
        setConflictNotice(
          (prev) => prev || t("后端诊断策略或探针绑定已变更，请核对最新链路与预算后再确认。")
        );
        setError(t("诊断配置已变化，请核对最新设置后重新确认。"));
        return;
      }
      setError(
        e instanceof Error
          ? e.message
          : t("无法开始诊断，请核对权限及后端状态。")
      );
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }

  return (
    <div className="space-y-3">
      {initialMode && (
        <div className="diag-card-subtle flex flex-wrap items-center justify-between gap-2 rounded-xl px-3 py-2 text-[11.5px] text-[var(--ink-2)]">
          <span className="inline-flex items-center gap-1.5 font-medium text-[var(--ink)]">
            <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
            <span>{t("已沿用原报告节点与后端，核对最新条件后即可发起诊断复测")}</span>
          </span>
          <span className="text-[11px] text-[var(--muted)]">
            {t("启动后可随时返回原报告")}
          </span>
        </div>
      )}

      <DiagnosticPicker
        compact
        backends={backends}
        mode={mode}
        count={1}
        params={params}
        items={items}
        disabled={busy}
        configChangedNotice={conflictNotice}
        onChange={(value) => {
          setMode(value);
          setError("");
          setConflictNotice("");
        }}
      />

      {mode && (
        <div className="diag-card space-y-2.5 rounded-xl p-3 text-xs">
          <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px] text-[var(--muted)] tabular-nums">
            <span className="inline-flex items-center gap-1.5 font-medium text-[var(--ink)]">
              <span className="rounded-full border border-[var(--brand-line)] bg-[var(--brand-soft)] px-2 py-0.5 text-[11px] font-semibold text-[var(--brand-ink)]">
                {group ? t("本群额度") : t("个人额度")}
              </span>
              <span>{t("1 个节点 · 1 次新任务")}</span>
            </span>
            <span>{t("结果页保留返回原报告入口")}</span>
          </div>

          {error && (
            <div
              role="alert"
              className="flex items-start gap-1.5 rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)]/70 px-2.5 py-2 text-xs font-medium text-[var(--bad)]"
            >
              <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span className="min-w-0 break-words">{error}</span>
            </div>
          )}

          <button
            type="button"
            disabled={Boolean(blocked || busy)}
            onClick={start}
            className="btn-primary flex w-full items-center justify-center gap-1.5 rounded-xl px-4 py-2.5 text-xs font-semibold"
          >
            {busy ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Play className="h-3.5 w-3.5 fill-current" />
            )}
            <span>{busy ? t("正在提交…") : t("开始诊断")}</span>
          </button>
        </div>
      )}
    </div>
  );
}
