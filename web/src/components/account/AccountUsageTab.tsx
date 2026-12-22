import React, { useState } from "react";
import {
  Activity,
  ArrowDownToLine,
  ArrowUpFromLine,
  Loader2,
  RefreshCw,
  Server,
  SlidersHorizontal,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { apiPut } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import {
  AlertBanner,
  Badge,
  Card,
  LimitsEditor,
  Modal,
  Skeleton,
} from "@/components/ui";
import { computeQuotaMeter } from "./accountHelpers";
import type { BackendQuotaView, GroupLimits, UsageView } from "@/types/api";

function QuotaProgressRow({
  label,
  usedText,
  limitText,
  used,
  limit,
}: {
  label: string;
  usedText: string;
  limitText: string;
  used: number;
  limit: number;
}) {
  const m = computeQuotaMeter(used, limit);
  return (
    <div className="space-y-1.5">
      <div className="flex items-center justify-between gap-2 text-xs tabular-nums">
        <span className="text-[var(--muted)]">{label}</span>
        <div className="flex items-center gap-1.5">
          <span className="font-semibold text-[var(--ink)]">{usedText}</span>
          <span className="text-[var(--muted)]">/ {limitText}</span>
          {!m.unlimited && (
            <span
              className={`rounded-md px-1.5 py-px text-[11px] font-semibold ${
                m.tone === "bad"
                  ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                  : m.tone === "warn"
                    ? "bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "bg-[var(--surface-3)]/80 text-[var(--muted)]"
              }`}
            >
              {m.pct}%
            </span>
          )}
        </div>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-[var(--surface-2)]">
        {m.unlimited ? (
          <div className="h-full w-full bg-[var(--surface-3)]/55" />
        ) : (
          <div
            className="h-full rounded-full transition-[width] duration-300"
            style={{
              width: `${Math.max(m.pct > 0 ? 3 : 0, m.pct)}%`,
              backgroundColor: m.tone === "ok" ? "var(--brand)" : m.barColor,
            }}
          />
        )}
      </div>
    </div>
  );
}

export function AccountUsageTab({
  usage,
  loading,
  onReload,
}: {
  usage: UsageView | null;
  loading: boolean;
  onReload: () => Promise<void>;
}) {
  const { account, activeGroup } = useApp();
  const { toast } = useToast();

  const [quotaModal, setQuotaModal] = useState<BackendQuotaView | null>(null);
  const [quotaDraft, setQuotaDraft] = useState<GroupLimits>({
    tasks: -1,
    download_bytes: -1,
    upload_bytes: -1,
  });
  const [savingQuota, setSavingQuota] = useState(false);

  async function saveBackendQuota(e: React.FormEvent) {
    e.preventDefault();
    if (!quotaModal) return;
    setSavingQuota(true);
    try {
      const scope = activeGroup
        ? `g:${activeGroup}`
        : `u:${account?.id || ""}`;
      await apiPut("/v1/admin/quota", {
        scope,
        backend_id: quotaModal.id,
        limits: quotaDraft,
      });
      setQuotaModal(null);
      toast(t("已保存后端额度。"), "ok");
      await onReload();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存额度失败"), "error");
    } finally {
      setSavingQuota(false);
    }
  }

  if (loading) return <Skeleton kind="report" />;
  if (!usage) return null;

  const summaryItems = [
    {
      label: t("月任务数"),
      icon: <Activity className="h-4 w-4 text-[var(--brand)]" />,
      usedNum: usage.used.tasks,
      limitNum: usage.limits.tasks,
      reservedText:
        usage.reserved.tasks > 0 ? t("预占 {0}", usage.reserved.tasks) : "",
      remainingText:
        usage.limits.tasks < 0
          ? t("不限")
          : String(Math.max(0, usage.remaining.tasks)),
      used: String(usage.used.tasks),
      limit: usage.limits.tasks < 0 ? t("不限") : String(usage.limits.tasks),
    },
    {
      label: t("月下载流量"),
      icon: <ArrowDownToLine className="h-4 w-4 text-[var(--brand)]" />,
      usedNum: usage.used.download_bytes,
      limitNum: usage.limits.download_bytes,
      reservedText:
        usage.reserved.download_bytes > 0
          ? t("预占 {0}", formatBytes(usage.reserved.download_bytes))
          : "",
      remainingText:
        usage.limits.download_bytes < 0
          ? t("不限")
          : formatBytes(Math.max(0, usage.remaining.download_bytes)),
      used: formatBytes(usage.used.download_bytes),
      limit: formatBytes(usage.limits.download_bytes),
    },
    {
      label: t("月上传流量"),
      icon: <ArrowUpFromLine className="h-4 w-4 text-[var(--brand-2)]" />,
      usedNum: usage.used.upload_bytes,
      limitNum: usage.limits.upload_bytes,
      reservedText:
        usage.reserved.upload_bytes > 0
          ? t("预占 {0}", formatBytes(usage.reserved.upload_bytes))
          : "",
      remainingText:
        usage.limits.upload_bytes < 0
          ? t("不限")
          : formatBytes(Math.max(0, usage.remaining.upload_bytes)),
      used: formatBytes(usage.used.upload_bytes),
      limit: formatBytes(usage.limits.upload_bytes),
    },
  ];

  return (
    <>
      <div className="space-y-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2 text-xs text-[var(--muted)]">
            <Badge tone="neutral" className="font-mono tabular-nums">
              {usage.period}
            </Badge>
            <span>
              {activeGroup
                ? t("当前展示本群空间本月配额与各后端用量。")
                : t("当前展示个人空间本月配额与各后端用量。")}
            </span>
          </div>
          <button
            type="button"
            onClick={() => void onReload()}
            className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            {t("刷新")}
          </button>
        </div>

        {usage.pending_reconciliation > 0 && (
          <AlertBanner tone="info">
            {t(
              "当前有 {0} 笔进行中任务的预扣额度待结算，完成后将自动按实际流量回补。",
              usage.pending_reconciliation
            )}
          </AlertBanner>
        )}

        {/* Monthly Quota Visual KPI Cards */}
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          {summaryItems.map((item, i) => {
            const m = computeQuotaMeter(item.usedNum, item.limitNum);
            return (
              <Card key={i}>
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-[var(--surface-2)]">
                      {item.icon}
                    </span>
                    <span className="text-xs font-semibold text-[var(--ink-2)]">
                      {item.label}
                    </span>
                  </div>
                  <span className="rounded-md bg-[var(--surface-2)] px-2 py-0.5 font-mono text-[11px] text-[var(--muted)] tabular-nums">
                    {usage.period}
                  </span>
                </div>

                <div className="mt-4 flex items-baseline justify-between gap-2 tabular-nums">
                  <div className="flex min-w-0 items-baseline gap-1.5">
                    <span className="truncate text-2xl font-semibold tracking-tight text-[var(--ink)]">
                      {item.used}
                    </span>
                    <span className="shrink-0 text-xs text-[var(--muted)]">
                      / {item.limit}
                    </span>
                  </div>
                  {m.unlimited ? (
                    <Badge tone="neutral">{t("不限")}</Badge>
                  ) : (
                    <Badge dot tone={m.tone}>
                      {m.pct}%
                    </Badge>
                  )}
                </div>

                <div className="mt-3.5 h-1.5 overflow-hidden rounded-full bg-[var(--surface-2)]">
                  {m.unlimited ? (
                    <div className="h-full w-full bg-[var(--surface-3)]/50" />
                  ) : (
                    <div
                      className="h-full rounded-full transition-[width] duration-300"
                      style={{
                        width: `${Math.max(m.pct > 0 ? 4 : 0, m.pct)}%`,
                        backgroundColor: m.tone === "ok" ? "var(--brand)" : m.barColor,
                      }}
                    />
                  )}
                </div>

                <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 text-xs tabular-nums text-[var(--muted)]">
                  <span>
                    {t("剩余")}：{item.remainingText}
                  </span>
                  {item.reservedText && (
                    <span className="inline-flex items-center gap-1.5">
                      <span
                        className="h-1.5 w-1.5 rounded-full bg-[var(--info)]"
                        aria-hidden="true"
                      />
                      <span>{item.reservedText}</span>
                    </span>
                  )}
                </div>
              </Card>
            );
          })}
        </div>

        {/* Per-Backend Usage Breakdown */}
        {(usage.backends || []).length > 0 && (
          <Card
            title={
              <span className="inline-flex items-center gap-2">
                <Server className="h-4 w-4 text-[var(--brand)]" />
                {t("各测速后端用量与配额")}
              </span>
            }
            subtitle={t("按测速后端分别统计本月任务数与上下行流量消耗。")}
          >
            <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2">
              {usage.backends!.map((b) => (
                <div
                  key={b.id}
                  className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 p-4"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="min-w-0 break-words text-sm font-semibold text-[var(--ink)]">
                      {b.name}
                    </span>
                    {usage.editable && (
                      <button
                        type="button"
                        onClick={() => {
                          setQuotaModal(b);
                          setQuotaDraft({ ...b.scope_limits });
                        }}
                        className="btn-secondary inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1 text-xs font-medium"
                      >
                        <SlidersHorizontal className="h-3 w-3" />
                        {t("调整额度")}
                      </button>
                    )}
                  </div>

                  <div className="mt-3.5 space-y-3">
                    <QuotaProgressRow
                      label={t("任务")}
                      used={b.scope_used.tasks}
                      limit={b.scope_limits.tasks}
                      usedText={String(b.scope_used.tasks)}
                      limitText={
                        b.scope_limits.tasks < 0
                          ? t("不限")
                          : String(b.scope_limits.tasks)
                      }
                    />
                    <QuotaProgressRow
                      label={t("下载")}
                      used={b.scope_used.download_bytes}
                      limit={b.scope_limits.download_bytes}
                      usedText={formatBytes(b.scope_used.download_bytes)}
                      limitText={formatBytes(b.scope_limits.download_bytes)}
                    />
                    <QuotaProgressRow
                      label={t("上传")}
                      used={b.scope_used.upload_bytes}
                      limit={b.scope_limits.upload_bytes}
                      usedText={formatBytes(b.scope_used.upload_bytes)}
                      limitText={formatBytes(b.scope_limits.upload_bytes)}
                    />
                  </div>
                </div>
              ))}
            </div>
          </Card>
        )}
      </div>

      {/* Edit Backend Quota Modal */}
      <Modal
        open={Boolean(quotaModal)}
        onClose={() => setQuotaModal(null)}
        title={t("保存后端额度")}
        subtitle={quotaModal?.name}
        size="md"
        footer={
          <>
            <button
              type="button"
              onClick={() => setQuotaModal(null)}
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="quota-edit-form"
              disabled={savingQuota}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {savingQuota && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("保存后端额度")}
            </button>
          </>
        }
      >
        <form id="quota-edit-form" onSubmit={saveBackendQuota}>
          <LimitsEditor
            value={quotaDraft}
            onChange={setQuotaDraft}
            ceiling={quotaModal?.total_limits}
          />
        </form>
      </Modal>
    </>
  );
}
