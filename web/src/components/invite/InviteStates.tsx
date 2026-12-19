import { diagnosticLabels } from "@/lib/diagnostics";
import React, { useEffect } from "react";
import {
  AlertCircle,
  CheckCircle2,
  Clock,
  ExternalLink,
  Globe,
  Hourglass,
  Link2Off,
  Loader2,
  Lock,
  LogIn,
  Moon,
  RefreshCw,
  SearchX,
  Send,
  ShieldAlert,
  ShieldCheck,
  ShieldOff,
  Sparkles,
  Sun,
  UserCheck,
  Users,
  UserX,
  X,
  XCircle,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import type { Tone } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import { getTelegramBridge, haptic, isMiniApp } from "@/lib/telegram";
import { Badge, Card, EmptyState, Skeleton } from "@/components/ui";
import type { InviteContext } from "@/types/api";

export const FATAL_INVITE_ERROR_CODES = new Set([
  "expired",
  "canceled",
  "used",
  "claimed_by_other",
  "not_group_member",
  "group_disabled",
  "wrong_recipient",
  "sponsor_changed",
  "not_found",
  "forbidden",
  "telegram_unlinked",
]);

export interface InviteErrorInfo {
  code: string;
  message: string;
  claimExpiresAt?: string;
}

export function formatCountdown(ms: number): string {
  const clamped = Math.max(0, Math.ceil(ms / 1000));
  const min = Math.floor(clamped / 60);
  const sec = clamped % 60;
  return `${String(min).padStart(2, "0")}:${String(sec).padStart(2, "0")}`;
}

export function describeInviteError(err: InviteErrorInfo): {
  icon: React.ReactNode;
  tone: Tone;
  title: string;
  description: string;
  retryable: boolean;
} {
  switch (err.code) {
    case "expired":
      return {
        icon: <Clock className="h-5 w-5" />,
        tone: "warn",
        title: t("测试邀请已过期"),
        description:
          err.message ||
          t("群聊邀请默认有效 15 分钟，请联系发起人在群内重新发起。"),
        retryable: false,
      };
    case "canceled":
      return {
        icon: <XCircle className="h-5 w-5" />,
        tone: "neutral",
        title: t("测试邀请已取消"),
        description:
          err.message || t("发起人已取消此次邀请，如需测试请在群内重新发起。"),
        retryable: false,
      };
    case "used":
      return {
        icon: <CheckCircle2 className="h-5 w-5" />,
        tone: "info",
        title: t("测试邀请已使用"),
        description:
          err.message || t("单次邀请名额已完成提交，无法重复使用。"),
        retryable: false,
      };
    case "claimed_by_other":
      return {
        icon: <Users className="h-5 w-5" />,
        tone: "warn",
        title: t("开放邀请 · 他人填写中"),
        description:
          err.message ||
          t(
            "当前开放邀请名额已被其他群成员临时锁定，若对方放弃或租约到期将自动释放。"
          ),
        retryable: true,
      };
    case "wrong_recipient":
      return {
        icon: <Lock className="h-5 w-5" />,
        tone: "bad",
        title: t("此邀请已定向发给其他群成员"),
        description:
          err.message ||
          t("该邀请已绑定给其他群成员，当前 Telegram 身份无法使用。"),
        retryable: false,
      };
    case "not_group_member":
      return {
        icon: <ShieldAlert className="h-5 w-5" />,
        tone: "bad",
        title: t("仅当前群成员可参与此邀请"),
        description:
          err.message ||
          t("系统未能核实您当前处于该 Telegram 群组中，无法继续访问。"),
        retryable: true,
      };
    case "group_disabled":
      return {
        icon: <ShieldOff className="h-5 w-5" />,
        tone: "bad",
        title: t("本群暂未开通测试"),
        description:
          err.message ||
          t("该群策略已停用或发起人权限已变更，请联系管理员检查群配置。"),
        retryable: true,
      };
    case "sponsor_changed":
      return {
        icon: <UserX className="h-5 w-5" />,
        tone: "bad",
        title: t("发起人身份已变更"),
        description:
          err.message || t("发起人的账号绑定已变更，本次邀请已失效。"),
        retryable: false,
      };
    case "telegram_unlinked":
      return {
        icon: <Link2Off className="h-5 w-5" />,
        tone: "warn",
        title: t("当前账号尚未绑定 Telegram"),
        description:
          err.message ||
          t(
            "请先在个人设置中绑定 Telegram 账号，或直接在 Telegram 群聊卡片中打开 Mini App。"
          ),
        retryable: false,
      };
    case "not_found":
      return {
        icon: <SearchX className="h-5 w-5" />,
        tone: "neutral",
        title: t("邀请不存在或已失效"),
        description:
          err.message ||
          t("请确认邀请链接完整，或返回 Telegram 群聊重新打开最新邀请卡片。"),
        retryable: false,
      };
    case "forbidden":
      return {
        icon: <ShieldAlert className="h-5 w-5" />,
        tone: "bad",
        title: t("无权访问此邀请"),
        description:
          err.message || t("仅本次邀请的发起人与受邀人可查看或操作此页面。"),
        retryable: false,
      };
    default:
      return {
        icon: <AlertCircle className="h-5 w-5" />,
        tone: "bad",
        title: t("无法加载邀请信息"),
        description:
          err.message || t("请检查网络连接后重试，或从 Telegram 群聊重新打开。"),
        retryable: true,
      };
  }
}

export function InviteChrome({
  children,
  footer,
  wide = false,
}: {
  children: React.ReactNode;
  footer?: React.ReactNode;
  wide?: boolean;
}) {
  const { theme, toggleTheme, lang, toggleLang } = useApp();
  const mini = isMiniApp();
  const widthClass = wide ? "max-w-[1320px]" : "max-w-2xl";

  // Keep Telegram Mini App BackButton hidden by default in InviteChrome so
  // the native Close button stays visible unless an overlay claims BackButton.
  useEffect(() => {
    const bridge = getTelegramBridge();
    if (!bridge?.isVersionAtLeast?.("6.1") || !bridge.BackButton) return;
    bridge.BackButton.hide();
  }, []);

  function closeMini() {
    haptic("light");
    getTelegramBridge()?.close?.();
  }

  return (
    <div className="relative flex min-h-[100dvh] flex-col bg-[var(--bg)] text-[var(--ink)]">
      <header className="nav-glass sticky top-0 z-30 border-b border-[var(--line)]">
        <div
          className={`mx-auto flex h-12 ${widthClass} items-center justify-between gap-3 px-4 transition-[max-width] duration-200`}
        >
          <div className="flex min-w-0 items-center gap-2.5">
            <img
              src="/assets/mark.svg"
              alt=""
              width={26}
              height={26}
              className="h-6.5 w-6.5 shrink-0 rounded-xl shadow-[var(--shadow-xs)]"
            />
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="truncate text-sm font-bold tracking-tight text-[var(--ink)]">
                Shione
              </span>
              <span className="hidden truncate text-[11px] text-[var(--muted)] min-[360px]:inline">
                {t("群聊受邀测速")}
              </span>
            </div>
          </div>

          <div className="flex shrink-0 items-center gap-1">
            <button
              type="button"
              onClick={toggleLang}
              className="btn-ghost inline-flex h-8 items-center gap-1 rounded-full px-2.5 text-xs font-medium"
            >
              <Globe className="h-3.5 w-3.5" />
              {lang === "en" ? "中文" : "EN"}
            </button>
            <button
              type="button"
              onClick={toggleTheme}
              aria-label={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              className="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-full"
            >
              {theme === "dark" ? (
                <Sun className="h-4 w-4" />
              ) : (
                <Moon className="h-4 w-4" />
              )}
            </button>
            {mini && (
              <button
                type="button"
                onClick={closeMini}
                aria-label={t("返回群聊")}
                className="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-full"
              >
                <X className="h-4 w-4" />
              </button>
            )}
          </div>
        </div>
      </header>

      <main
        className={`relative z-10 mx-auto w-full ${widthClass} flex-1 px-4 pt-3.5 transition-[max-width] duration-200 sm:pt-5 ${
          footer
            ? "pb-[calc(9rem+env(safe-area-inset-bottom))] sm:pb-[calc(7rem+env(safe-area-inset-bottom))]"
            : "pb-[calc(2.25rem+env(safe-area-inset-bottom))]"
        }`}
      >
        {children}
      </main>

      {footer && (
        <div className="nav-glass fixed inset-x-0 bottom-0 z-30 border-t border-[var(--line)]">
          <div
            className={`mx-auto ${widthClass} px-4 pt-2.5 pb-[max(0.75rem,env(safe-area-inset-bottom))]`}
          >
            {footer}
          </div>
        </div>
      )}
    </div>
  );
}

export function InviteContextHero({
  invite,
  inviteRemainingMs,
  claimRemainingMs,
  compact = false,
}: {
  invite: InviteContext;
  inviteRemainingMs: number;
  claimRemainingMs: number;
  compact?: boolean;
}) {
  const showExpiryCountdown =
    invite.state === "open" ||
    invite.state === "claimed" ||
    invite.state === "pending_confirm";
  const expiryWarn = inviteRemainingMs > 0 && inviteRemainingMs < 2 * 60 * 1000;

  if (compact) {
    return (
      <section className="card-surface overflow-hidden rounded-2xl">
        <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 sm:px-4">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
            <span className="inline-flex min-w-0 items-center gap-1.5 text-[13.5px] font-semibold text-[var(--ink)]">
              <Users className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
              <span className="truncate">
                {invite.group_title || invite.group_id}
              </span>
            </span>
            <span className="text-xs text-[var(--muted)]">
              · {t("由 {0} 邀请", invite.sponsor_name || t("群成员"))}
            </span>
            <Badge tone={invite.quota_scope === "personal" ? "info" : "neutral"}>
              {invite.quota_scope === "personal"
                ? t("个人额度赞助")
                : t("本群额度")}
            </Badge>
            {invite.require_confirm && (
              <Badge tone="warn">{t("需发起人确认")}</Badge>
            )}
          </div>

          {showExpiryCountdown && (
            <div className="flex shrink-0 items-center gap-1.5">
              <span
                className={`inline-flex items-center gap-1 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-[11px] font-semibold tabular-nums ${
                  expiryWarn
                    ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "border-[var(--line)] bg-[var(--surface-2)]/75 text-[var(--ink-2)]"
                }`}
              >
                <Clock className="h-3 w-3" />
                {formatCountdown(inviteRemainingMs)}
              </span>
              {invite.recipient_id === 0 &&
                invite.can_submit &&
                claimRemainingMs > 0 && (
                  <span className="hidden text-[11px] text-[var(--muted)] tabular-nums sm:inline">
                    {t("锁定 {0}", formatCountdown(claimRemainingMs))}
                  </span>
                )}
            </div>
          )}
        </div>

        <div className="flex items-center gap-1.5 border-t border-[var(--line)] bg-[var(--ok-soft)]/40 px-3.5 py-1.5 text-[11px] text-[var(--ink-2)] sm:px-4">
          <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-[var(--ok)]" />
          <span className="min-w-0 break-words">
            {t("原始订阅仅用于本次解析，绝不发往群聊或泄露给无关成员。")}
          </span>
        </div>
      </section>
    );
  }

  return (
    <section className="card-surface overflow-hidden rounded-2xl">
      <div className="px-4 py-3 sm:px-5">
        <div className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="inline-flex max-w-full items-center gap-1.5 text-sm font-semibold text-[var(--ink)] sm:text-[15px]">
                <Users className="h-4 w-4 shrink-0 text-[var(--brand)]" />
                <span className="truncate">
                  {invite.group_title || invite.group_id}
                </span>
              </span>
              {invite.recipient_id === 0 ? (
                <Badge tone="brand">{t("群内开放名额")}</Badge>
              ) : (
                <Badge tone="info">
                  <UserCheck className="h-3 w-3 shrink-0" />
                  <span className="max-w-[160px] truncate">
                    {invite.recipient_name
                      ? t("定向 · {0}", invite.recipient_name)
                      : t("定向邀请")}
                  </span>
                </Badge>
              )}
            </div>
            <p className="mt-0.5 text-xs text-[var(--muted)]">
              {t("由 {0} 发起邀请", invite.sponsor_name || t("群成员"))}
            </p>
          </div>

          {showExpiryCountdown && (
            <div className="flex flex-wrap items-center gap-2 sm:shrink-0 sm:flex-col sm:items-end sm:gap-0.5">
              <span
                className={`inline-flex items-center gap-1 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-xs font-semibold tabular-nums ${
                  expiryWarn
                    ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "border-[var(--line)] bg-[var(--surface-2)]/70 text-[var(--ink)]"
                }`}
              >
                <Clock className="h-3 w-3" />
                {t("剩余 {0}", formatCountdown(inviteRemainingMs))}
              </span>
              {invite.recipient_id === 0 &&
                invite.can_submit &&
                claimRemainingMs > 0 && (
                  <span className="text-[11px] text-[var(--muted)] tabular-nums">
                    {t("名额锁定 {0}", formatCountdown(claimRemainingMs))}
                  </span>
                )}
            </div>
          )}
        </div>

        <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
          <Badge tone={invite.quota_scope === "personal" ? "info" : "neutral"}>
            {invite.quota_scope === "personal"
              ? t("个人额度赞助")
              : t("本群额度")}
          </Badge>
          <Badge tone={invite.require_confirm ? "warn" : "ok"}>
            {invite.require_confirm ? t("需发起人确认") : t("一键直接开测")}
          </Badge>
          {(invite.backends || []).map((bk) => (
            <Badge key={bk.id} tone="neutral">
              <span
                className={`h-1.5 w-1.5 rounded-full ${
                  bk.state === "online"
                    ? "bg-[var(--ok)]"
                    : bk.state === "degraded"
                      ? "bg-[var(--warn)]"
                      : "bg-[var(--bad)]"
                }`}
              />
              {bk.name || bk.id}
            </Badge>
          ))}
        </div>
      </div>

      <div className="flex items-center gap-2 border-t border-[var(--line)] bg-[var(--ok-soft)]/50 px-4 py-2 text-[11px] text-[var(--ink-2)] sm:px-5">
        <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-[var(--ok)]" />
        <span>
          {t("原始订阅仅用于本次解析，绝不发往群聊或泄露给无关成员。")}
        </span>
      </div>
    </section>
  );
}

export function InviteEmptyState({
  mini,
  authorized,
  onCloseToGroup,
}: {
  mini: boolean;
  authorized: boolean;
  onCloseToGroup: () => void;
}) {
  return (
    <InviteChrome>
      <div className="pt-8">
        <EmptyState
          icon={<SearchX className="h-5 w-5" />}
          title={t("邀请链接不完整")}
          description={t(
            "未检测到有效的邀请标识，请返回 Telegram 群聊点击邀请卡片重新进入。"
          )}
          action={
            mini ? (
              <button
                type="button"
                onClick={onCloseToGroup}
                className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
              >
                {t("返回群聊")}
              </button>
            ) : authorized ? (
              <button
                type="button"
                onClick={() => navigateTo("home")}
                className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
              >
                {t("前往工作台")}
              </button>
            ) : undefined
          }
        />
      </div>
    </InviteChrome>
  );
}

export function InviteUnauthenticatedState({
  onRequestLogin,
}: {
  onRequestLogin?: () => void;
}) {
  return (
    <InviteChrome>
      <div className="pt-4 space-y-4">
        <div className="card-surface overflow-hidden rounded-3xl shadow-[var(--shadow-md)]">
          <div className="border-b border-[var(--line)] px-5 py-7 text-center sm:px-6">
            <div className="mx-auto mb-3.5 flex h-12 w-12 items-center justify-center rounded-2xl border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]">
              <Send className="h-5 w-5" />
            </div>
            <h1 className="text-base font-bold tracking-tight text-[var(--ink)] sm:text-lg">
              {t("通过 Telegram 验证受邀身份")}
            </h1>
            <p className="mx-auto mt-1.5 max-w-md text-xs leading-relaxed text-[var(--muted)]">
              {t(
                "此页面为群聊受邀测速专属入口。为保护群组配额与您的订阅隐私，系统需核验您的 Telegram 身份与群成员资格，无需注册账号。"
              )}
            </p>
          </div>

          <div className="space-y-3 p-5">
            <div className="rounded-xl border border-[var(--brand-line)] bg-[var(--brand-soft)]/45 p-4">
              <div className="flex items-start gap-3">
                <div className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-[var(--line)] bg-[var(--surface)] text-[var(--brand-ink)]">
                  <Sparkles className="h-4 w-4" />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-semibold text-[var(--ink)]">
                      {t("推荐：在 Telegram 内免登录打开")}
                    </span>
                    <Badge tone="brand">{t("零注册")}</Badge>
                  </div>
                  <p className="mt-1 text-xs leading-relaxed text-[var(--ink-2)]">
                    {t(
                      "请返回原 Telegram 群聊，点击邀请卡片上的「网页提交」或「私聊提交」按钮，系统将自动完成免登录验身。"
                    )}
                  </p>
                </div>
              </div>
            </div>

            {onRequestLogin && (
              <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/45 p-4">
                <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                  <div className="min-w-0 flex-1">
                    <div className="text-sm font-semibold text-[var(--ink)]">
                      {t("已有已绑定 Telegram 的网页账号？")}
                    </div>
                    <p className="mt-0.5 text-xs leading-relaxed text-[var(--muted)]">
                      {t("登录该账号后，系统将自动返回此受邀测试页面。")}
                    </p>
                  </div>
                  <button
                    type="button"
                    onClick={onRequestLogin}
                    className="btn-secondary inline-flex shrink-0 items-center gap-1.5 self-start whitespace-nowrap rounded-lg px-3.5 py-2 text-xs font-semibold sm:self-auto"
                  >
                    <LogIn className="h-3.5 w-3.5" />
                    {t("登录已有账号")}
                  </button>
                </div>
              </div>
            )}

            <div className="flex items-start gap-2 rounded-xl border border-[var(--ok-line)] bg-[var(--ok-soft)] px-3.5 py-2.5 text-xs text-[var(--ink-2)]">
              <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-[var(--ok)]" />
              <span>
                {t(
                  "原始订阅仅用于本次受邀解析，绝不发往群聊，也不会为您开通或暴露任何无关的工作台数据。"
                )}
              </span>
            </div>
          </div>
        </div>
      </div>
    </InviteChrome>
  );
}

export function InviteLoadingState() {
  return (
    <InviteChrome>
      <div className="space-y-4">
        <div className="flex items-center gap-2 text-xs text-[var(--muted)]">
          <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--brand)]" />
          <span>{t("正在核验邀请状态与群成员资格…")}</span>
        </div>
        <Skeleton kind="form" />
      </div>
    </InviteChrome>
  );
}

export function InviteErrorState({
  error,
  claimRemainingMs,
  mini,
  authorized,
  onRetry,
  onCloseToGroup,
}: {
  error: InviteErrorInfo;
  claimRemainingMs: number;
  mini: boolean;
  authorized: boolean;
  onRetry: () => void;
  onCloseToGroup: () => void;
}) {
  const desc = describeInviteError(error);
  const toneBox: Record<Tone, string> = {
    ok: "bg-[var(--ok-soft)] text-[var(--ok)] border-[var(--ok-line)]",
    warn: "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn-line)]",
    bad: "bg-[var(--bad-soft)] text-[var(--bad)] border-[var(--bad-line)]",
    info: "bg-[var(--info-soft)] text-[var(--info)] border-[var(--info-line)]",
    neutral:
      "bg-[var(--surface-2)] text-[var(--muted)] border-[var(--line-strong)]",
  };

  return (
    <InviteChrome>
      <div className="pt-6">
        <div className="card-surface mx-auto max-w-lg rounded-3xl p-6 text-center shadow-[var(--shadow-md)] sm:p-8">
          <div
            className={`mx-auto mb-4 flex h-13 w-13 items-center justify-center rounded-2xl border ${toneBox[desc.tone]}`}
          >
            {desc.icon}
          </div>
          <h1 className="text-base font-bold tracking-tight text-[var(--ink)] sm:text-lg">
            {desc.title}
          </h1>
          <p className="mx-auto mt-2 max-w-sm text-xs leading-relaxed text-[var(--muted)] sm:text-[13px]">
            {desc.description}
          </p>

          {error.code === "claimed_by_other" && claimRemainingMs > 0 && (
            <div className="mt-4 inline-flex items-center gap-1.5 rounded-full border border-[var(--warn-line)] bg-[var(--warn-soft)] px-3 py-1 text-xs font-semibold text-[var(--warn)] tabular-nums">
              <Clock className="h-3.5 w-3.5" />
              {t("预计最迟释放倒计时：{0}", formatCountdown(claimRemainingMs))}
            </div>
          )}

          <div className="mt-6 flex flex-wrap items-center justify-center gap-2.5">
            {desc.retryable && (
              <button
                type="button"
                onClick={onRetry}
                className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t("重新检查")}
              </button>
            )}
            {error.code === "telegram_unlinked" && !mini && (
              <button
                type="button"
                onClick={() => navigateTo("account")}
                className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
              >
                <ExternalLink className="h-3.5 w-3.5" />
                {t("前往绑定 Telegram")}
              </button>
            )}
            {mini && (
              <button
                type="button"
                onClick={onCloseToGroup}
                className={
                  desc.retryable
                    ? "btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
                    : "btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                }
              >
                {t("返回群聊")}
              </button>
            )}
            {!mini && authorized && error.code !== "telegram_unlinked" && (
              <button
                type="button"
                onClick={() => navigateTo("home")}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
              >
                {t("前往工作台")}
              </button>
            )}
          </div>
        </div>
      </div>
    </InviteChrome>
  );
}

export function InviteReleasedState({
  invite,
  mini,
  onReopen,
  onCloseToGroup,
}: {
  invite: InviteContext;
  mini: boolean;
  onReopen: () => void;
  onCloseToGroup: () => void;
}) {
  return (
    <InviteChrome>
      <div className="pt-6">
        <div className="card-surface mx-auto max-w-lg rounded-3xl p-6 text-center shadow-[var(--shadow-md)] sm:p-8">
          <div className="mx-auto mb-4 flex h-12 w-12 items-center justify-center rounded-2xl border border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)]">
            <CheckCircle2 className="h-5 w-5" />
          </div>
          <h1 className="text-base font-bold text-[var(--ink)] sm:text-lg">
            {t("已放弃本次邀请")}
          </h1>
          <p className="mx-auto mt-2 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
            {invite.recipient_id === 0
              ? t("名额已释放回群聊，其他群成员现在可以领取此开放邀请。")
              : t("您已退出此次受邀提交，原群聊邀请在有效期内仍可重新打开。")}
          </p>
          <div className="mt-6 flex flex-wrap items-center justify-center gap-2.5">
            {mini && (
              <button
                type="button"
                onClick={onCloseToGroup}
                className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
              >
                {t("返回群聊")}
              </button>
            )}
            <button
              type="button"
              onClick={onReopen}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t("重新打开邀请")}
            </button>
          </div>
        </div>
      </div>
    </InviteChrome>
  );
}

export function InviteSponsorClaimedState({
  invite,
  inviteRemainingMs,
  claimRemainingMs,
  mini,
  onRefresh,
  onCloseToGroup,
}: {
  invite: InviteContext;
  inviteRemainingMs: number;
  claimRemainingMs: number;
  mini: boolean;
  onRefresh: () => void;
  onCloseToGroup: () => void;
}) {
  return (
    <InviteChrome>
      <div className="space-y-4">
        <InviteContextHero
          invite={invite}
          inviteRemainingMs={inviteRemainingMs}
          claimRemainingMs={claimRemainingMs}
        />
        <Card>
          <div className="flex flex-col items-center py-6 text-center">
            <div className="mb-3.5 flex h-12 w-12 items-center justify-center rounded-2xl border border-[var(--info-line)] bg-[var(--info-soft)] text-[var(--info)]">
              <Users className="h-5 w-5 animate-pulse" />
            </div>
            <h2 className="text-base font-bold text-[var(--ink)]">
              {t("已有群成员正在填写此开放邀请")}
            </h2>
            <p className="mt-1.5 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
              {t(
                "为避免冲突，当前页面以只读模式展示。对方提交后将自动同步进度，若放弃或租约到期名额会自动释放。"
              )}
            </p>
            {claimRemainingMs > 0 && (
              <div className="mt-3.5 inline-flex items-center gap-1.5 rounded-full border border-[var(--line)] bg-[var(--surface-2)] px-3 py-1 text-xs font-medium text-[var(--ink-2)] tabular-nums">
                <Clock className="h-3.5 w-3.5" />
                {t("当前租约剩余 {0}", formatCountdown(claimRemainingMs))}
              </div>
            )}
            <div className="mt-6 flex flex-wrap items-center justify-center gap-2.5">
              <button
                type="button"
                onClick={onRefresh}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t("刷新状态")}
              </button>
              {mini && (
                <button
                  type="button"
                  onClick={onCloseToGroup}
                  className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                >
                  {t("返回群聊")}
                </button>
              )}
            </div>
          </div>
        </Card>
      </div>
    </InviteChrome>
  );
}

export function InvitePendingConfirmState({
  invite,
  inviteRemainingMs,
  claimRemainingMs,
  mini,
  openingWorkspace,
  onRefresh,
  onOpenSponsorWorkspace,
  onCloseToGroup,
}: {
  invite: InviteContext;
  inviteRemainingMs: number;
  claimRemainingMs: number;
  mini: boolean;
  openingWorkspace: boolean;
  onRefresh: () => void;
  onOpenSponsorWorkspace: () => void;
  onCloseToGroup: () => void;
}) {
  return (
    <InviteChrome>
      <div className="space-y-4">
        <InviteContextHero
          invite={invite}
          inviteRemainingMs={inviteRemainingMs}
          claimRemainingMs={claimRemainingMs}
        />
        <Card>
          <div className="flex flex-col items-center py-6 text-center">
            <div className="mb-3.5 flex h-12 w-12 items-center justify-center rounded-2xl border border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]">
              <Hourglass className="h-5 w-5 animate-pulse" />
            </div>
            <Badge tone="warn" dot>{t("等待发起人确认")}</Badge>
            <h2 className="mt-2.5 text-base font-bold text-[var(--ink)]">
              {t("已接收 {0} 个节点，等待确认开测", invite.draft_nodes || 0)}
            </h2>
            <p className="mt-1.5 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
              {t(
                "发起人 {0} 确认后测试将立即启动，此页面会自动同步实时进度，您也可以直接返回群聊等待结果。",
                invite.sponsor_name || t("群成员")
              )}
            </p>

            <div className="mt-4 grid w-full max-w-sm grid-cols-2 gap-2.5 rounded-2xl border border-[var(--line)] bg-[var(--surface-2)]/60 p-3.5 text-left text-xs">
              <div>
                <div className="text-[11px] text-[var(--muted)]">
                  {t("测试方案")}
                </div>
                <div className="mt-0.5 break-words font-semibold text-[var(--ink)]">
                  {invite.diagnostic && Object.hasOwn(diagnosticLabels, invite.diagnostic)
                    ? t(diagnosticLabels[invite.diagnostic]) : invite.preset?.name || t("默认方案")}
                </div>
              </div>
              <div>
                <div className="text-[11px] text-[var(--muted)]">
                  {t("已暂存节点")}
                </div>
                <div className="mt-0.5 font-semibold text-[var(--ink)] tabular-nums">
                  {t("{0} 个", invite.draft_nodes || 0)}
                </div>
              </div>
            </div>

            <div className="mt-6 flex flex-wrap items-center justify-center gap-2.5">
              <button
                type="button"
                onClick={onRefresh}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t("刷新状态")}
              </button>
              {invite.role === "sponsor" && invite.draft_id && (
                <button
                  type="button"
                  disabled={openingWorkspace}
                  onClick={onOpenSponsorWorkspace}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                >
                  {openingWorkspace ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <CheckCircle2 className="h-3.5 w-3.5" />
                  )}
                  {t("前往工作台确认")}
                </button>
              )}
              {mini && (
                <button
                  type="button"
                  onClick={onCloseToGroup}
                  className={
                    invite.role === "sponsor" && invite.draft_id
                      ? "btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
                      : "btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                  }
                >
                  {t("返回群聊")}
                </button>
              )}
            </div>
          </div>
        </Card>
      </div>
    </InviteChrome>
  );
}
