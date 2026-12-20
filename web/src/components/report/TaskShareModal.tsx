import React, { useCallback, useEffect, useState } from "react";
import {
  Copy,
  ExternalLink,
  Link2,
  Loader2,
  Plus,
  Shield,
  Trash2,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost } from "@/lib/api";
import { copyText, formatDateTime } from "@/lib/format";
import { AlertBanner, Badge, Modal, SegmentedControl } from "@/components/ui";
import type { TaskShare } from "@/types/api";

export interface TaskShareModalProps {
  open: boolean;
  onClose: () => void;
  taskId: string;
  taskTitle: string;
}

type ShareTTL = "24h" | "7d" | "30d";

export function TaskShareModal({
  open,
  onClose,
  taskId,
  taskTitle,
}: TaskShareModalProps) {
  const { toast, confirm } = useToast();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [shares, setShares] = useState<TaskShare[]>([]);
  const [ttl, setTtl] = useState<ShareTTL>("7d");
  const [manualLink, setManualLink] = useState("");
  const [creating, setCreating] = useState(false);
  const [revokingId, setRevokingId] = useState("");

  const loadShares = useCallback(async () => {
    if (!taskId) return;
    setLoading(true);
    setError("");
    try {
      const res = await api<{ shares: TaskShare[] }>(
        `/v1/tasks/${encodeURIComponent(taskId)}/shares`
      );
      setShares(res.shares || []);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("加载分享链接失败。"));
    } finally {
      setLoading(false);
    }
  }, [taskId]);

  useEffect(() => {
    setManualLink("");
    if (open) {
      void loadShares();
    }
  }, [open, loadShares]);

  const buildShareUrl = (share: TaskShare): string => {
    const path = share.share_path || `/share/${share.token}`;
    return `${window.location.origin}${path.startsWith("/") ? path : `/${path}`}`;
  };

  async function createShare() {
    if (!taskId || creating || loading) return;
    setCreating(true);
    setError("");
    try {
      const created = await apiPost<TaskShare>(
        `/v1/tasks/${encodeURIComponent(taskId)}/shares`,
        { ttl }
      );
      setShares((prev) => [created, ...prev]);
      const fullUrl = buildShareUrl(created);
      const copied = await copyText(fullUrl);
      setManualLink(copied ? "" : fullUrl);
      toast(
        copied
          ? t("已创建只读分享链接并复制到剪贴板。")
          : t("已创建只读分享链接。"),
        "ok"
      );
    } catch (e) {
      const msg = e instanceof Error ? e.message : t("创建分享链接失败。");
      setError(msg);
      toast(msg, "error");
    } finally {
      setCreating(false);
    }
  }

  async function revokeShare(share: TaskShare) {
    const ok = await confirm({
      title: t("撤销此分享链接"),
      message: t("撤销后链接立即失效，已下载的副本仍会保留。"),
      confirmText: t("确认撤销"),
      danger: true,
    });
    if (!ok) return;
    setRevokingId(share.id);
    try {
      await apiDel(
        `/v1/tasks/${encodeURIComponent(taskId)}/shares/${encodeURIComponent(share.id)}`
      );
      setManualLink("");
      setShares(prev => prev.filter(item => item.id !== share.id));
      toast(t("已撤销分享链接。"), "ok");
      await loadShares();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("撤销失败"), "error");
    } finally {
      setRevokingId("");
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("分享脱敏只读报告")}
      subtitle={taskTitle}
      size="md"
    >
      <div className="space-y-4">
        <div className="flex items-start gap-2.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-3 text-xs text-[var(--ink-2)]">
          <Shield className="mt-0.5 h-4 w-4 shrink-0 text-[var(--brand)]" />
          <p className="leading-relaxed">
            {t(
              "分享链接支持匿名只读查看与实时进度推送，系统会强制隐藏/脱敏所有 IP 地址、原始节点配置与订阅来源，且不提供导出节点或复测功能。"
            )}
          </p>
        </div>

        {/* Create Share Controls */}
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--line)] bg-[var(--surface)] p-3.5">
          <div className="space-y-1">
            <div className="text-xs font-semibold text-[var(--ink)]">
              {t("链接有效期")}
            </div>
            <SegmentedControl<ShareTTL>
              size="sm"
              ariaLabel={t("链接有效期")}
              value={ttl}
              onChange={setTtl}
              options={[
                { value: "24h", label: t("24 小时") },
                { value: "7d", label: t("7 天") },
                { value: "30d", label: t("30 天") },
              ]}
            />
          </div>
          <button
            type="button"
            disabled={creating || loading}
            onClick={createShare}
            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
          >
            {creating ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Plus className="h-3.5 w-3.5" />
            )}
            {t("生成分享链接")}
          </button>
        </div>

        {error && <AlertBanner tone="bad">{error}</AlertBanner>}

        {manualLink && (
          <label className="block space-y-2 text-xs text-[var(--ink)]">
            <span>{t("自动复制失败，请手动复制现有链接。")}</span>
            <input className="field-input" readOnly value={manualLink} onFocus={e => e.target.select()} />
          </label>
        )}

        {/* Existing Shares List */}
        <div className="space-y-2">
          <div className="flex items-center justify-between text-xs font-semibold text-[var(--ink-2)]">
            <span>{t("已创建的分享链接")}</span>
            <span className="font-normal text-[var(--muted)] tabular-nums">
              {t("共 {0} 条", shares.length)}
            </span>
          </div>

          {loading ? (
            <div className="flex items-center justify-center gap-2 py-6 text-xs text-[var(--muted)]">
              <Loader2 className="h-4 w-4 animate-spin" />
              {t("正在加载…")}
            </div>
          ) : shares.length === 0 ? (
            <div className="rounded-xl border border-dashed border-[var(--line-strong)] py-6 text-center text-xs text-[var(--muted)]">
              {t("尚未创建任何分享链接。")}
            </div>
          ) : (
            <div className="max-h-64 space-y-2 overflow-y-auto pr-0.5">
              {shares.map((s) => {
                const fullUrl = buildShareUrl(s);
                const statusText = s.revoked_at
                  ? t("已撤销")
                  : s.active
                    ? t("有效")
                    : t("已过期");
                const tone = s.revoked_at
                  ? "neutral"
                  : s.active
                    ? "ok"
                    : "warn";
                return (
                  <div
                    key={s.id}
                    className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-3 text-xs"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-2">
                        <Link2 className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
                        <code className="truncate font-mono text-[11.5px] text-[var(--ink)]">
                          {fullUrl}
                        </code>
                        <Badge tone={tone} dot>
                          {statusText}
                        </Badge>
                      </div>
                      <div className="flex shrink-0 items-center gap-1">
                        {s.active && (
                          <>
                            <button
                              type="button"
                              onClick={async () => {
                                const ok = await copyText(fullUrl);
                                setManualLink(ok ? "" : fullUrl);
                                toast(
                                  ok ? t("已复制分享链接。") : t("复制失败"),
                                  ok ? "ok" : "error"
                                );
                              }}
                              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-[11px] font-medium"
                            >
                              <Copy className="h-3 w-3" />
                              {t("复制")}
                            </button>
                            <a
                              href={fullUrl}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] text-[var(--muted)] hover:text-[var(--ink)]"
                              title={t("在新标签页打开")}
                            >
                              <ExternalLink className="h-3 w-3" />
                            </a>
                            <button
                              type="button"
                              disabled={revokingId === s.id}
                              onClick={() => revokeShare(s)}
                              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] text-[var(--muted)] hover:text-[var(--bad)]"
                              title={t("撤销链接")}
                            >
                              {revokingId === s.id ? (
                                <Loader2 className="h-3 w-3 animate-spin" />
                              ) : (
                                <Trash2 className="h-3 w-3" />
                              )}
                              {t("撤销")}
                            </button>
                          </>
                        )}
                      </div>
                    </div>
                    <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                      <span>
                        {t("创建于")} {formatDateTime(s.created_at)}
                      </span>
                      <span>
                        {t("到期于")} {formatDateTime(s.expires_at)}
                      </span>
                      {s.revoked_at && (
                        <span>
                          {t("撤销于")} {formatDateTime(s.revoked_at)}
                        </span>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </Modal>
  );
}
