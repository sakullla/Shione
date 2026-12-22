import React from "react";
import { Calendar, Gauge, X } from "lucide-react";
import { t } from "@/i18n";
import { formatBytes, formatUnixDate } from "@/lib/format";
import { Badge } from "@/components/ui";
import type { SubscriptionUserInfo } from "@/types/api";

export function SubscriptionInfoCard({
  info,
  source,
  onDismiss,
  className = "",
}: {
  info: SubscriptionUserInfo;
  source?: string;
  onDismiss?: () => void;
  className?: string;
}) {
  const upload = Math.max(0, Number(info.upload || 0));
  const download = Math.max(0, Number(info.download || 0));
  const used = upload + download;
  const total = Math.max(0, Number(info.total || 0));
  const remaining = total > 0 ? Math.max(0, total - used) : 0;
  const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;

  const expireSec = Number(info.expire || 0);
  const expireDate = formatUnixDate(expireSec);
  const nowSec = Math.floor(Date.now() / 1000);
  const daysLeft =
    expireSec > 0 ? Math.ceil((expireSec - nowSec) / 86400) : null;
  const isExpired = daysLeft !== null && daysLeft < 0;

  const barColor =
    pct >= 95
      ? "bg-[var(--bad)]"
      : pct >= 80
        ? "bg-[var(--warn)]"
        : "bg-[var(--brand)]";

  return (
    <div
      className={`rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/45 px-3.5 py-3 text-xs ${className}`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="inline-flex items-center gap-1.5 font-semibold text-[var(--ink)]">
            <Gauge className="h-3.5 w-3.5 text-[var(--brand)]" />
            {t("订阅流量与到期概览")}
          </span>
          {source && (
            <span className="font-mono text-xs text-[var(--muted)]">
              {source}
            </span>
          )}
          {total > 0 && (
            <Badge
              tone={pct >= 95 ? "bad" : pct >= 80 ? "warn" : "info"}
              className="tabular-nums"
            >
              {pct}%
            </Badge>
          )}
        </div>

        <div className="flex items-center gap-2">
          {expireDate ? (
            <span
              className={`inline-flex items-center gap-1 text-xs font-medium tabular-nums ${
                isExpired
                  ? "text-[var(--bad)]"
                  : daysLeft !== null && daysLeft <= 7
                    ? "text-[var(--warn)]"
                    : "text-[var(--ink-2)]"
              }`}
            >
              <Calendar className="h-3.5 w-3.5" />
              {isExpired
                ? t("已过期 ({0})", expireDate)
                : daysLeft !== null
                  ? t("到期 {0}（剩余 {1} 天）", expireDate, daysLeft)
                  : t("到期 {0}", expireDate)}
            </span>
          ) : (
            <span className="inline-flex items-center gap-1 text-xs text-[var(--muted)]">
              <Calendar className="h-3.5 w-3.5" />
              {t("到期时间不限 / 未知")}
            </span>
          )}
          {onDismiss && (
            <button
              type="button"
              onClick={onDismiss}
              aria-label={t("关闭")}
              className="btn-ghost rounded-lg p-1 text-[var(--muted)] hover:text-[var(--ink)]"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </div>
      </div>

      {total > 0 && (
        <div className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-3)]">
          <div
            className={`h-full rounded-full transition-[width] duration-300 ${barColor}`}
            style={{ width: `${Math.max(used > 0 ? 2 : 0, pct)}%` }}
          />
        </div>
      )}

      <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-[var(--muted)] tabular-nums">
        <span>
          {t("已用")}{" "}
          <strong className="font-semibold text-[var(--ink-2)]">
            {formatBytes(used)}
          </strong>
        </span>
        {total > 0 && (
          <>
            <span>
              {t("剩余")}{" "}
              <strong className="font-semibold text-[var(--ink-2)]">
                {formatBytes(remaining)}
              </strong>
            </span>
            <span>
              {t("总量")}{" "}
              <strong className="font-semibold text-[var(--ink-2)]">
                {formatBytes(total)}
              </strong>
            </span>
          </>
        )}
        <span className="opacity-85">
          ↑ {formatBytes(upload)} · ↓ {formatBytes(download)}
        </span>
      </div>
    </div>
  );
}
