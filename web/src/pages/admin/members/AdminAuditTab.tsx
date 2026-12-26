import React, { useCallback, useEffect, useRef, useState } from "react";
import { ChevronLeft, ChevronRight, RotateCcw } from "lucide-react";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatDateTime } from "@/lib/format";
import { Card, SearchInput } from "@/components/ui";
import type { AuditEntry } from "@/types/api";

const AUDIT_PAGE_SIZE = 50;

export function AdminAuditTab() {
  const [auditList, setAuditList] = useState<AuditEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [auditQuery, setAuditQuery] = useState("");
  const [auditAction, setAuditAction] = useState("");
  const [auditActor, setAuditActor] = useState("");
  const [applied, setApplied] = useState({
    q: "",
    action: "",
    actor: "",
    offset: 0,
    nonce: 0,
  });
  const reqSeqRef = useRef(0);
  const debounceRef = useRef<number | null>(null);

  const commitFilters = useCallback(
    (q: string, action: string, actor: string, bumpNonce = false) => {
      const nextQ = q.trim();
      const nextAction = action.trim();
      const nextActor = actor.trim();
      setApplied((prev) => {
        if (
          !bumpNonce &&
          prev.q === nextQ &&
          prev.action === nextAction &&
          prev.actor === nextActor &&
          prev.offset === 0
        ) {
          return prev;
        }
        return {
          q: nextQ,
          action: nextAction,
          actor: nextActor,
          offset: 0,
          nonce: bumpNonce ? prev.nonce + 1 : prev.nonce,
        };
      });
    },
    []
  );

  // Instant debounced filtering as the admin types
  useEffect(() => {
    if (debounceRef.current !== null) {
      window.clearTimeout(debounceRef.current);
    }
    debounceRef.current = window.setTimeout(() => {
      commitFilters(auditQuery, auditAction, auditActor);
    }, 260);
    return () => {
      if (debounceRef.current !== null) {
        window.clearTimeout(debounceRef.current);
      }
    };
  }, [auditQuery, auditAction, auditActor, commitFilters]);

  useEffect(() => {
    const controller = new AbortController();
    const reqSeq = ++reqSeqRef.current;

    setLoading(true);
    const params = new URLSearchParams();
    params.set("limit", String(AUDIT_PAGE_SIZE));
    params.set("offset", String(Math.max(0, applied.offset)));
    if (applied.q) params.set("q", applied.q);
    if (applied.action) params.set("action", applied.action);
    if (applied.actor) params.set("actor", applied.actor);

    api<AuditEntry[]>(`/v1/admin/audit?${params.toString()}`, {
      signal: controller.signal,
    })
      .then((list) => {
        if (controller.signal.aborted || reqSeq !== reqSeqRef.current) return;
        setAuditList(list || []);
      })
      .catch((err) => {
        if (
          controller.signal.aborted ||
          reqSeq !== reqSeqRef.current ||
          (err instanceof DOMException && err.name === "AbortError")
        ) {
          return;
        }
        setAuditList([]);
      })
      .finally(() => {
        if (!controller.signal.aborted && reqSeq === reqSeqRef.current) {
          setLoading(false);
        }
      });

    return () => {
      controller.abort();
    };
  }, [applied]);

  const currentPage = Math.floor(applied.offset / AUDIT_PAGE_SIZE) + 1;
  const hasPrev = applied.offset > 0;
  const hasNext = auditList.length >= AUDIT_PAGE_SIZE;
  const hasFilters = Boolean(
    auditQuery.trim() ||
      auditAction.trim() ||
      auditActor.trim() ||
      applied.q ||
      applied.action ||
      applied.actor
  );

  return (
    <Card
      title={t("操作审计记录")}
      subtitle={t("记录账号变更、测速后端配置、策略修改等管理操作（绝不包含明文密钥）。")}
      noPadding
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (debounceRef.current !== null) {
            window.clearTimeout(debounceRef.current);
          }
          commitFilters(auditQuery, auditAction, auditActor, true);
        }}
        className="flex flex-col gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/25 px-5 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:px-6"
      >
        <SearchInput
          value={auditQuery}
          onChange={setAuditQuery}
          size="sm"
          placeholder={t("关键词（动作 / 对象 / 操作者）…")}
          containerClassName="min-w-0 flex-1 sm:min-w-[180px]"
        />
        <input
          type="text"
          value={auditAction}
          onChange={(e) => setAuditAction(e.target.value)}
          placeholder={t("动作前缀（如 settings / backend）")}
          aria-label={t("按动作筛选")}
          className="field-input w-full py-1.5 font-mono text-xs sm:w-44"
        />
        <input
          type="text"
          value={auditActor}
          onChange={(e) => setAuditActor(e.target.value)}
          placeholder={t("操作者 ID 或名称")}
          aria-label={t("按操作者筛选")}
          className="field-input w-full py-1.5 text-xs sm:w-36"
        />
        {hasFilters && (
          <button
            type="button"
            onClick={() => {
              if (debounceRef.current !== null) {
                window.clearTimeout(debounceRef.current);
              }
              setAuditQuery("");
              setAuditAction("");
              setAuditActor("");
              commitFilters("", "", "", true);
            }}
            className="btn-ghost inline-flex shrink-0 items-center gap-1 rounded-lg px-2 py-1.5 text-xs text-[var(--muted)] hover:text-[var(--ink)]"
          >
            <RotateCcw className="h-3 w-3" />
            {t("重置")}
          </button>
        )}
        <button type="submit" className="sr-only">
          {t("查询")}
        </button>
      </form>

      {loading && auditList.length === 0 ? (
        <div className="p-5 text-xs text-[var(--muted)]">{t("加载中…")}</div>
      ) : auditList.length === 0 ? (
        <div className="p-6 text-center text-xs text-[var(--muted)]">
          {t("暂无匹配的审计记录。")}
        </div>
      ) : (
        <div className={loading ? "opacity-60 transition-opacity" : ""}>
          <div className="hidden overflow-x-auto sm:block">
            <table className="w-full text-left text-xs">
              <thead>
                <tr className="border-b border-[var(--line)] text-[11px] font-medium text-[var(--muted)]">
                  <th className="px-5 py-2.5">{t("时间")}</th>
                  <th className="px-4 py-2.5">{t("操作者")}</th>
                  <th className="px-4 py-2.5">{t("动作")}</th>
                  <th className="px-5 py-2.5">{t("对象")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--line)]">
                {auditList.map((entry, idx) => (
                  <tr
                    key={`${entry.at}-${idx}`}
                    className="hover:bg-[var(--surface-2)]/30"
                  >
                    <td className="whitespace-nowrap px-5 py-2.5 tabular-nums text-[var(--muted)]">
                      {formatDateTime(entry.at)}
                    </td>
                    <td className="px-4 py-2.5 font-medium text-[var(--ink)]">
                      {entry.actor_name || entry.actor}
                    </td>
                    <td className="px-4 py-2.5 font-mono text-[11.5px] text-[var(--brand-ink)]">
                      {entry.action}
                    </td>
                    <td className="break-all px-5 py-2.5 font-mono text-[var(--muted)]">
                      {entry.subject || "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <div className="divide-y divide-[var(--line)] sm:hidden">
            {auditList.map((entry, idx) => (
              <div
                key={`${entry.at}-${idx}`}
                className="space-y-1 px-4 py-3 text-xs"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="font-semibold text-[var(--ink)]">
                    {entry.actor_name || entry.actor}
                  </span>
                  <span className="shrink-0 text-[11px] tabular-nums text-[var(--muted)]">
                    {formatDateTime(entry.at)}
                  </span>
                </div>
                <div className="break-all font-mono text-[var(--brand-ink)]">
                  {entry.action}
                </div>
                {entry.subject && (
                  <div className="break-all font-mono text-[11px] text-[var(--muted)]">
                    {entry.subject}
                  </div>
                )}
              </div>
            ))}
          </div>
        </div>
      )}

      {(applied.offset > 0 || auditList.length > 0) && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] px-5 py-3 text-xs sm:px-6">
          <span className="tabular-nums text-[var(--muted)]">
            {t("第 {0} 页 · 本页 {1} 条", currentPage, auditList.length)}
          </span>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={!hasPrev || loading}
              onClick={() =>
                setApplied((prev) => ({
                  ...prev,
                  offset: Math.max(0, prev.offset - AUDIT_PAGE_SIZE),
                }))
              }
              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              {t("上一页")}
            </button>
            <button
              type="button"
              disabled={!hasNext || loading}
              onClick={() =>
                setApplied((prev) => ({
                  ...prev,
                  offset: prev.offset + AUDIT_PAGE_SIZE,
                }))
              }
              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
            >
              {t("下一页")}
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      )}
    </Card>
  );
}
