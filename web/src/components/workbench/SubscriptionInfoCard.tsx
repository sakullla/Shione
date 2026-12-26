import React from "react";
import { Calendar, Gauge, X } from "lucide-react";
import { t } from "@/i18n";
import { formatBytes, formatUnixDate } from "@/lib/format";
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

  const pctTextColor =
    pct >= 95
      ? "text-[var(--bad)]"
      : pct >= 80
        ? "text-[var(--warn)]"
        : "text-[var(--ink-2)]";

  return (
    <div
      className={`flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 text-xs tabular-nums text-[var(--muted)] ${className}`}
    >
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <span className="inline-flex items-center gap-1.5 font-medium text-[var(--ink-2)]">
          <Gauge className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
          <span>
            {total > 0
              ? `${formatBytes(used)} / ${formatBytes(total)}`
              : `${t("已用")} ${formatBytes(used)}`}
          </span>
        </span>

        {total > 0 && (
          <span className="inline-flex items-center gap-2">
            <span className="h-1.5 w-20 overflow-hidden rounded-full bg-[var(--surface-3)] sm:w-24">
              <span
                className={`block h-full rounded-full transition-[width] duration-300 ${barColor}`}
                style={{ width: `${Math.max(used > 0 ? 3 : 0, pct)}%` }}
              />
            </span>
            <span className={`font-medium ${pctTextColor}`}>{pct}%</span>
          </span>
        )}

        {total > 0 && (
          <span>
            {t("剩余")}{" "}
            <span className="font-medium text-[var(--ink-2)]">
              {formatBytes(remaining)}
            </span>
          </span>
        )}

        <span className="hidden opacity-85 sm:inline">
          ↑ {formatBytes(upload)} · ↓ {formatBytes(download)}
        </span>

        {source && (
          <span className="hidden max-w-[160px] truncate font-mono text-[11px] opacity-80 xl:inline">
            {source}
          </span>
        )}
      </div>

      <div className="flex shrink-0 items-center gap-2">
        {expireDate ? (
          <span
            className={`inline-flex items-center gap-1 font-medium ${
              isExpired
                ? "text-[var(--bad)]"
                : daysLeft !== null && daysLeft <= 7
                  ? "text-[var(--warn)]"
                  : "text-[var(--ink-2)]"
            }`}
          >
            <Calendar className="h-3 w-3 shrink-0" />
            {isExpired
              ? t("已过期 ({0})", expireDate)
              : daysLeft !== null
                ? t("到期 {0}（剩余 {1} 天）", expireDate, daysLeft)
                : t("到期 {0}", expireDate)}
          </span>
        ) : (
          <span className="inline-flex items-center gap-1 text-[var(--muted)]">
            <Calendar className="h-3 w-3 shrink-0" />
            {t("到期时间不限 / 未知")}
          </span>
        )}

        {onDismiss && (
          <button
            type="button"
            onClick={onDismiss}
            aria-label={t("关闭")}
            className="btn-ghost -mr-1 rounded-md p-1 text-[var(--muted)] hover:text-[var(--ink)]"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        )}
      </div>
    </div>
  );
}
