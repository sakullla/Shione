import React, { useCallback, useEffect, useState } from "react";
import {
  BarChart3,
  Bookmark,
  Check,
  CheckCircle2,
  Copy,
  KeyRound,
  Link2,
  Loader2,
  Play,
  RefreshCw,
  Send,
  SlidersHorizontal,
  Trash2,
  Unlink,
  User,
} from "lucide-react";
import { PagedList } from "@/components/PagedList";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import { copyText, formatBytes, formatDateTime, type Tone } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  LimitsEditor,
  Modal,
  PageHeader,
  SegmentedControl,
  Skeleton,
} from "@/components/ui";
import type {
  BackendQuotaView,
  GroupLimits,
  LinkChallenge,
  Rule,
  UsageView,
} from "@/types/api";

type AccountTab = "profile" | "usage" | "rules";

function computeQuotaMeter(used: number, limit: number): {
  unlimited: boolean;
  pct: number;
  tone: Tone;
  barColor: string;
} {
  if (limit < 0) {
    return {
      unlimited: true,
      pct: 0,
      tone: "neutral",
      barColor: "var(--brand)",
    };
  }
  const pct =
    limit === 0 ? 100 : Math.min(100, Math.round((used / limit) * 100));
  if (pct >= 90 || limit === 0) {
    return { unlimited: false, pct, tone: "bad", barColor: "var(--bad)" };
  }
  if (pct >= 75) {
    return { unlimited: false, pct, tone: "warn", barColor: "var(--warn)" };
  }
  return { unlimited: false, pct, tone: "ok", barColor: "var(--ok)" };
}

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
    <div className="space-y-1">
      <div className="flex items-center justify-between gap-2 text-xs tabular-nums">
        <span className="text-[var(--muted)]">{label}</span>
        <div className="flex items-center gap-1.5">
          <span className="font-medium text-[var(--ink)]">{usedText}</span>
          <span className="text-[var(--muted)]">/ {limitText}</span>
          {!m.unlimited && (
            <span
              className={`rounded px-1 py-px text-[10px] font-semibold ${
                m.tone === "bad"
                  ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                  : m.tone === "warn"
                    ? "bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "bg-[var(--surface-2)] text-[var(--muted)]"
              }`}
            >
              {m.pct}%
            </span>
          )}
        </div>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-[var(--surface-2)]">
        {m.unlimited ? (
          <div className="h-full w-full bg-[var(--surface-3)]/50" />
        ) : (
          <div
            className="h-full rounded-full transition-[width] duration-300"
            style={{
              width: `${Math.max(m.pct > 0 ? 3 : 0, m.pct)}%`,
              background: m.barColor,
            }}
          />
        )}
      </div>
    </div>
  );
}

export function AccountPage({
  initialTab = "profile",
}: {
  initialTab?: AccountTab;
}) {
  const { account, authSource, activeGroup, refreshAccount, logout } = useApp();
  const { toast, confirm } = useToast();

  const [tab, setTab] = useState<AccountTab>(initialTab);
  useEffect(() => {
    setTab(initialTab);
  }, [initialTab]);

  function selectTab(next: AccountTab) {
    setTab(next);
    navigateTo(next === "profile" ? "account" : `account/${next}`);
  }

  // Profile & Password
  const [displayName, setDisplayName] = useState(account?.name || "");
  const [savingProfile, setSavingProfile] = useState(false);
  const [currentPwd, setCurrentPwd] = useState("");
  const [newPwd, setNewPwd] = useState("");
  const [confirmPwd, setConfirmPwd] = useState("");
  const [savingPwd, setSavingPwd] = useState(false);

  // Telegram Link (3-step wizard)
  const [tgIdInput, setTgIdInput] = useState("");
  const [challenge, setChallenge] = useState<LinkChallenge | null>(null);
  const [manualCode, setManualCode] = useState("");
  const [tgBusy, setTgBusy] = useState(false);

  // Usage
  const [usage, setUsage] = useState<UsageView | null>(null);
  const [usageLoading, setUsageLoading] = useState(false);
  const [quotaModal, setQuotaModal] = useState<BackendQuotaView | null>(null);
  const [quotaDraft, setQuotaDraft] = useState<GroupLimits>({
    tasks: -1,
    download_bytes: -1,
    upload_bytes: -1,
  });
  const [savingQuota, setSavingQuota] = useState(false);

  // Rules
  const [rules, setRules] = useState<Rule[]>([]);
  const [rulesLoading, setRulesLoading] = useState(false);

  useEffect(() => {
    setDisplayName(account?.name || "");
  }, [account?.name]);

  const loadUsage = useCallback(async () => {
    setUsageLoading(true);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const res = await api<UsageView>(`/v1/usage${qs}`);
      setUsage(res);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("加载资源用量失败"), "error");
    } finally {
      setUsageLoading(false);
    }
  }, [activeGroup, toast]);

  const loadRules = useCallback(async () => {
    setRulesLoading(true);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const res = await api<{ rules: Rule[] }>(`/v1/rules${qs}`);
      setRules(res.rules || []);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("加载常用方案失败"), "error");
    } finally {
      setRulesLoading(false);
    }
  }, [activeGroup, toast]);

  useEffect(() => {
    if (tab === "usage") loadUsage();
    if (tab === "rules") loadRules();
  }, [tab, loadUsage, loadRules]);

  useEffect(() => {
    if (tab !== "profile" || authSource !== "password" || account?.telegram_id)
      return;
    api<LinkChallenge>("/v1/auth/telegram/link")
      .then((c) => {
        if (c?.telegram_id) {
          setChallenge((prev) => ({
            ...c,
            code: c.code || prev?.code,
          }));
        }
      })
      .catch(() => {});
  }, [tab, authSource, account?.telegram_id]);

  async function saveProfile(e: React.FormEvent) {
    e.preventDefault();
    setSavingProfile(true);
    try {
      await apiPut("/v1/auth/profile", { name: displayName.trim() });
      await refreshAccount();
      toast(t("已更新个人资料。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("更新失败"), "error");
    } finally {
      setSavingProfile(false);
    }
  }

  async function savePassword(e: React.FormEvent) {
    e.preventDefault();
    if (newPwd.length < 8) {
      toast(t("密码长度需至少 8 位。"), "warn");
      return;
    }
    if (newPwd !== confirmPwd) {
      toast(t("两次输入的密码不一致。"), "warn");
      return;
    }
    setSavingPwd(true);
    try {
      await apiPost("/v1/auth/password", {
        current_password: currentPwd,
        new_password: newPwd,
      });
      await refreshAccount();
      setCurrentPwd("");
      setNewPwd("");
      setConfirmPwd("");
      toast(t("密码已更新，其他设备会话已失效。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("修改密码失败"), "error");
    } finally {
      setSavingPwd(false);
    }
  }

  const tgIdTrimmed = tgIdInput.trim();
  const tgIdInvalid = tgIdTrimmed.length > 0 && !/^\d+$/.test(tgIdTrimmed);

  async function startLink(e: React.FormEvent) {
    e.preventDefault();
    if (!/^\d+$/.test(tgIdTrimmed)) {
      toast(t("Telegram ID 应为纯数字。"), "warn");
      return;
    }
    setTgBusy(true);
    try {
      const c = await apiPost<LinkChallenge>("/v1/auth/telegram/link", {
        telegram_id: tgIdTrimmed,
      });
      setChallenge(c);
      toast(t("已生成绑定码，请在 Telegram 机器人中发送确认。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("生成绑定码失败"), "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function checkLinkStatus() {
    setTgBusy(true);
    try {
      const c = await api<LinkChallenge>("/v1/auth/telegram/link");
      setChallenge((prev) => ({
        ...c,
        code: c.code || prev?.code,
      }));
      if (c.proved) toast(t("机器人已确认，请点击「完成绑定」。"), "ok");
      else toast(t("尚未收到机器人确认，请先发送绑定码。"), "info");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("查询状态失败"), "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function finishLink() {
    const codeToUse = (challenge?.code || manualCode).trim();
    if (!codeToUse) {
      toast(t("请输入绑定码，或重新生成绑定码。"), "warn");
      return;
    }
    setTgBusy(true);
    try {
      await apiPost("/v1/auth/telegram/confirm", { code: codeToUse });
      toast(t("Telegram 绑定完成，请重新登录。"), "ok");
      await logout();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("确认绑定失败"), "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function unlinkTelegram() {
    const ok = await confirm({
      title: t("解除 Telegram 绑定"),
      message: t("解绑后，Telegram 机器人将不再关联此 Web 账号。"),
      confirmText: t("确认解绑"),
      danger: true,
    });
    if (!ok) return;
    setTgBusy(true);
    try {
      await apiPost("/v1/auth/telegram/unlink", {});
      await refreshAccount();
      setChallenge(null);
      toast(t("已解除 Telegram 绑定。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("解绑失败"), "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function deleteRule(rule: Rule) {
    const ok = await confirm({
      title: t("删除方案「{0}」", rule.name),
      message: t("删除后无法恢复，历史任务记录不受影响。"),
      confirmText: t("删除"),
      danger: true,
    });
    if (!ok) return;
    try {
      await apiDel(`/v1/rules/${encodeURIComponent(rule.id)}`);
      setRules((prev) => prev.filter((r) => r.id !== rule.id));
      toast(t("已删除常用方案。"), "ok");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("删除失败"), "error");
    }
  }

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
      await loadUsage();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存额度失败"), "error");
    } finally {
      setSavingQuota(false);
    }
  }

  // Telegram 3-step wizard active step: 1 = enter ID, 2 = bot confirmation, 3 = ready to finish
  const tgWizardStep = !challenge ? 1 : challenge.proved ? 3 : 2;
  const pwdMismatch = confirmPwd.length > 0 && newPwd !== confirmPwd;
  const pwdTooShort = newPwd.length > 0 && newPwd.length < 8;

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        title={t("账号")}
        subtitle={t("管理个人资料、Telegram 绑定、月度配额用量与常用测速方案。")}
      />

      {/* Shared SegmentedControl sub-navigation */}
      <div className="max-w-full overflow-x-auto">
        <SegmentedControl<AccountTab>
          ariaLabel={t("账号设置分区")}
          value={tab}
          onChange={selectTab}
          options={[
            {
              value: "profile",
              label: t("资料与绑定"),
              icon: <User className="h-3.5 w-3.5" />,
            },
            {
              value: "usage",
              label: t("资源用量"),
              icon: <BarChart3 className="h-3.5 w-3.5" />,
            },
            {
              value: "rules",
              label: t("常用方案"),
              icon: <Bookmark className="h-3.5 w-3.5" />,
              badge: tab === "rules" && rules.length > 0 ? rules.length : undefined,
            },
          ]}
        />
      </div>

      {/* Tab 1: Profile, Password, 3-Step Telegram Link Wizard */}
      {tab === "profile" && (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2 lg:gap-5">
          <Card
            title={t("基本信息")}
            subtitle={
              account?.username
                ? `${t("登录名")}: ${account.username}`
                : undefined
            }
          >
            <form onSubmit={saveProfile} className="space-y-4">
              <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("显示名称")}</span>
                <input
                  type="text"
                  required
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  className="field-input"
                />
              </label>
              <div className="flex items-center gap-2 text-xs text-[var(--muted)]">
                <span>{t("角色")}：</span>
                <Badge tone={account?.role === "admin" ? "brand" : "neutral"}>
                  {account?.role === "admin" ? t("实例管理员") : t("成员")}
                </Badge>
              </div>
              <button
                type="submit"
                disabled={savingProfile}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
              >
                {savingProfile && (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                )}
                {t("保存资料")}
              </button>
            </form>
          </Card>

          <Card
            title={
              <span className="inline-flex items-center gap-1.5">
                <Send className="h-4 w-4 text-[var(--brand)]" />
                {t("Telegram 账号绑定")}
              </span>
            }
            subtitle={t(
              "绑定后可在 Web 与 Telegram 机器人之间同步任务历史、额度与常用方案。"
            )}
          >
            {account?.telegram_id ? (
              <div className="flex flex-col gap-3 rounded-xl border border-[var(--ok-line)] bg-[var(--ok-soft)] px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
                <div className="flex min-w-0 items-center gap-2.5">
                  <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--ok)]" />
                  <div className="min-w-0">
                    <div className="text-xs font-semibold text-[var(--ink)]">
                      {t("已绑定 Telegram")}
                    </div>
                    <div className="break-all font-mono text-xs text-[var(--muted)] tabular-nums">
                      ID: {account.telegram_id}
                    </div>
                  </div>
                </div>
                {authSource === "password" && (
                  <button
                    type="button"
                    disabled={tgBusy}
                    onClick={unlinkTelegram}
                    className="btn-secondary inline-flex shrink-0 items-center gap-1 self-start whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--bad)] sm:self-auto"
                  >
                    <Unlink className="h-3.5 w-3.5" />
                    {t("解除绑定")}
                  </button>
                )}
              </div>
            ) : authSource !== "password" ? (
              <AlertBanner tone="info">
                {t("请使用独立账号密码登录后再进行 Telegram 绑定或解绑操作。")}
              </AlertBanner>
            ) : (
              <div className="space-y-4">
                {/* 3-Step Visual Progress Indicator */}
                <ol
                  aria-label={t("Telegram 绑定步骤")}
                  className="grid grid-cols-3 gap-1.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/60 p-1.5"
                >
                  {[
                    { num: 1, label: t("输入 ID") },
                    { num: 2, label: t("机器人确认") },
                    { num: 3, label: t("完成绑定") },
                  ].map((st) => {
                    const done = tgWizardStep > st.num;
                    const active = tgWizardStep === st.num;
                    return (
                      <li
                        key={st.num}
                        className={`flex items-center justify-center gap-1.5 rounded-lg px-2 py-1.5 text-[11px] font-medium transition-colors ${
                          active
                            ? "border border-[var(--line)] bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)]"
                            : done
                              ? "text-[var(--ok)]"
                              : "text-[var(--muted)]"
                        }`}
                      >
                        <span
                          className={`flex h-4 w-4 shrink-0 items-center justify-center rounded-full text-[10px] font-bold tabular-nums ${
                            done
                              ? "bg-[var(--ok)] text-white"
                              : active
                                ? "bg-[var(--brand)] text-[var(--brand-on)]"
                                : "bg-[var(--surface-3)] text-[var(--muted)]"
                          }`}
                        >
                          {done ? <Check className="h-2.5 w-2.5" /> : st.num}
                        </span>
                        <span className="truncate">{st.label}</span>
                      </li>
                    );
                  })}
                </ol>

                {!challenge ? (
                  <form onSubmit={startLink} className="space-y-3">
                    <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("你的数字 Telegram ID")}</span>
                      <input
                        type="text"
                        inputMode="numeric"
                        required
                        aria-invalid={tgIdInvalid || undefined}
                        value={tgIdInput}
                        onChange={(e) => setTgIdInput(e.target.value)}
                        placeholder={t("可在机器人发送 /start 查看")}
                        className="field-input font-mono tabular-nums"
                      />
                    </label>
                    {tgIdInvalid && (
                      <p className="text-[11px] text-[var(--bad)]">
                        {t("Telegram ID 应为纯数字。")}
                      </p>
                    )}
                    <button
                      type="submit"
                      disabled={tgBusy || tgIdInvalid || !tgIdTrimmed}
                      className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                    >
                      {tgBusy ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Link2 className="h-3.5 w-3.5" />
                      )}
                      {t("获取绑定码")}
                    </button>
                  </form>
                ) : (
                  <div className="space-y-3 text-xs">
                    <div
                      className={`rounded-xl border p-3.5 space-y-2.5 ${
                        challenge.proved
                          ? "border-[var(--ok-line)] bg-[var(--ok-soft)]/50"
                          : "border-[var(--line)] bg-[var(--surface-2)]/55"
                      }`}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-semibold text-[var(--ink)]">
                          {challenge.proved
                            ? t("机器人已确认身份，请完成绑定")
                            : t("在 Telegram 机器人私聊中发送以下指令")}
                        </span>
                        <Badge tone={challenge.proved ? "ok" : "info"}>
                          {challenge.proved ? t("已确认") : t("等待确认")}
                        </Badge>
                      </div>

                      {challenge.code ? (
                        <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface)] px-3 py-2 font-mono text-xs">
                          <code className="min-w-0 break-all">
                            /link {challenge.code}
                          </code>
                          <button
                            type="button"
                            onClick={async () => {
                              await copyText(`/link ${challenge.code}`);
                              toast(t("已复制绑定指令。"), "ok");
                            }}
                            aria-label={t("复制")}
                            className="btn-ghost shrink-0 rounded-md p-1"
                          >
                            <Copy className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      ) : (
                        <div className="space-y-1.5">
                          <p className="text-[var(--muted)]">
                            {t(
                              "页面刷新后不再回显绑定码。若已在机器人确认，请在下方输入之前获取的绑定码，或点击「重新生成」。"
                            )}
                          </p>
                          <input
                            type="text"
                            value={manualCode}
                            onChange={(e) => setManualCode(e.target.value)}
                            placeholder={t("输入之前获取的绑定码")}
                            className="field-input font-mono text-xs"
                          />
                        </div>
                      )}

                      <p className="text-[11px] text-[var(--muted)]">
                        {t("完成绑定后当前会话将失效，需重新登录。")}
                      </p>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                      {!challenge.proved && (
                        <button
                          type="button"
                          disabled={tgBusy}
                          onClick={checkLinkStatus}
                          className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                        >
                          {tgBusy ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <RefreshCw className="h-3.5 w-3.5" />
                          )}
                          {t("检查确认状态")}
                        </button>
                      )}
                      <button
                        type="button"
                        disabled={
                          tgBusy ||
                          !challenge.proved ||
                          !(challenge.code || manualCode.trim())
                        }
                        onClick={finishLink}
                        className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
                      >
                        {tgBusy && challenge.proved && (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        )}
                        {t("完成绑定")}
                      </button>
                      <button
                        type="button"
                        disabled={tgBusy}
                        onClick={() => {
                          setTgIdInput(challenge.telegram_id || "");
                          setChallenge(null);
                          setManualCode("");
                        }}
                        className="btn-ghost rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)]"
                      >
                        {t("重新生成")}
                      </button>
                    </div>
                  </div>
                )}
              </div>
            )}
          </Card>

          {authSource === "password" && (
            <Card
              title={
                <span className="inline-flex items-center gap-1.5">
                  <KeyRound className="h-4 w-4 text-[var(--brand)]" />
                  {t("修改密码")}
                </span>
              }
              className="lg:col-span-2"
            >
              <form
                onSubmit={savePassword}
                className="grid grid-cols-1 gap-3.5 sm:grid-cols-3"
              >
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("当前密码")}</span>
                  <input
                    type="password"
                    autoComplete="current-password"
                    required
                    value={currentPwd}
                    onChange={(e) => setCurrentPwd(e.target.value)}
                    className="field-input"
                  />
                </label>
                <div className="space-y-1">
                  <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("新密码（至少 8 位）")}</span>
                    <input
                      type="password"
                      autoComplete="new-password"
                      required
                      minLength={8}
                      aria-invalid={pwdTooShort || undefined}
                      value={newPwd}
                      onChange={(e) => setNewPwd(e.target.value)}
                      className="field-input"
                    />
                  </label>
                  {pwdTooShort && (
                    <p className="text-[11px] text-[var(--warn)]">
                      {t("密码长度需至少 8 位。")}
                    </p>
                  )}
                </div>
                <div className="space-y-1">
                  <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("确认新密码")}</span>
                    <input
                      type="password"
                      autoComplete="new-password"
                      required
                      minLength={8}
                      aria-invalid={pwdMismatch || undefined}
                      value={confirmPwd}
                      onChange={(e) => setConfirmPwd(e.target.value)}
                      className="field-input"
                    />
                  </label>
                  {pwdMismatch && (
                    <p className="text-[11px] text-[var(--bad)]">
                      {t("两次输入的密码不一致。")}
                    </p>
                  )}
                </div>
                <div className="sm:col-span-3">
                  <button
                    type="submit"
                    disabled={savingPwd || pwdTooShort || pwdMismatch}
                    className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                  >
                    {savingPwd && (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    )}
                    {t("更新密码")}
                  </button>
                </div>
              </form>
            </Card>
          )}
        </div>
      )}

      {/* Tab 2: Usage & Quotas with Semantic Threshold Bars */}
      {tab === "usage" &&
        (usageLoading ? (
          <Skeleton kind="report" />
        ) : usage ? (
          <div className="space-y-4 sm:space-y-5">
            {usage.pending_reconciliation > 0 && (
              <AlertBanner tone="info">
                {t(
                  "当前有 {0} 笔进行中任务的预扣额度待结算，完成后将自动按实际流量回补。",
                  usage.pending_reconciliation
                )}
              </AlertBanner>
            )}

            <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-3">
              {[
                {
                  label: t("月任务数"),
                  usedNum: usage.used.tasks,
                  limitNum: usage.limits.tasks,
                  reservedText:
                    usage.reserved.tasks > 0
                      ? t("预占 {0}", usage.reserved.tasks)
                      : "",
                  used: String(usage.used.tasks),
                  limit:
                    usage.limits.tasks < 0
                      ? t("不限")
                      : String(usage.limits.tasks),
                },
                {
                  label: t("月下载流量"),
                  usedNum: usage.used.download_bytes,
                  limitNum: usage.limits.download_bytes,
                  reservedText:
                    usage.reserved.download_bytes > 0
                      ? t("预占 {0}", formatBytes(usage.reserved.download_bytes))
                      : "",
                  used: formatBytes(usage.used.download_bytes),
                  limit: formatBytes(usage.limits.download_bytes),
                },
                {
                  label: t("月上传流量"),
                  usedNum: usage.used.upload_bytes,
                  limitNum: usage.limits.upload_bytes,
                  reservedText:
                    usage.reserved.upload_bytes > 0
                      ? t("预占 {0}", formatBytes(usage.reserved.upload_bytes))
                      : "",
                  used: formatBytes(usage.used.upload_bytes),
                  limit: formatBytes(usage.limits.upload_bytes),
                },
              ].map((item, i) => {
                const m = computeQuotaMeter(item.usedNum, item.limitNum);
                return (
                  <Card key={i}>
                    <div className="flex items-center justify-between gap-2 text-xs text-[var(--muted)]">
                      <span className="font-medium">{item.label}</span>
                      <span className="font-mono text-[11px] tabular-nums">
                        {usage.period}
                      </span>
                    </div>

                    <div className="mt-2 flex items-baseline justify-between gap-2 tabular-nums">
                      <div className="flex items-baseline gap-1.5 min-w-0">
                        <span className="truncate text-xl font-semibold tracking-tight text-[var(--ink)]">
                          {item.used}
                        </span>
                        <span className="shrink-0 text-xs text-[var(--muted)]">
                          / {item.limit}
                        </span>
                      </div>
                      {m.unlimited ? (
                        <Badge tone="neutral">{t("不限")}</Badge>
                      ) : (
                        <Badge tone={m.tone}>{m.pct}%</Badge>
                      )}
                    </div>

                    <div className="mt-3 h-1.5 overflow-hidden rounded-full bg-[var(--surface-2)]">
                      {m.unlimited ? (
                        <div className="h-full w-full bg-[var(--surface-3)]/45" />
                      ) : (
                        <div
                          className="h-full rounded-full transition-[width] duration-300"
                          style={{
                            width: `${Math.max(m.pct > 0 ? 3 : 0, m.pct)}%`,
                            background: m.barColor,
                          }}
                        />
                      )}
                    </div>

                    {item.reservedText && (
                      <div className="mt-1.5 text-[11px] text-[var(--muted)] tabular-nums">
                        {item.reservedText}
                      </div>
                    )}
                  </Card>
                );
              })}
            </div>

            {(usage.backends || []).length > 0 && (
              <Card
                title={t("各执行节点用量与配额")}
                subtitle={t("按执行节点分别统计本月任务数与上下行流量消耗。")}
              >
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  {usage.backends!.map((b) => (
                    <div
                      key={b.id}
                      className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-4"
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
                            className="btn-secondary inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1 text-xs font-medium"
                          >
                            <SlidersHorizontal className="h-3 w-3" />
                            {t("调整额度")}
                          </button>
                        )}
                      </div>

                      <div className="mt-3 space-y-2.5">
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
        ) : null)}

      {/* Tab 3: Saved Rules */}
      {tab === "rules" &&
        (rulesLoading ? (
          <Skeleton kind="list" />
        ) : rules.length === 0 ? (
          <EmptyState
            icon={<Bookmark className="h-5 w-5" />}
            title={t("暂无常用方案")}
            description={t(
              "在「测速」工作台配置好检测项与筛选条件后，可一键保存为常用方案。"
            )}
            action={
              <a
                href="#home"
                className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
              >
                {t("前往测速工作台")}
              </a>
            }
          />
        ) : (
          <Card noPadding>
            <PagedList
              items={rules}
              pageSize={25}
              nameOf={(rule) => rule.name}
              searchClassName="border-b border-[var(--line)] bg-[var(--surface-2)]/35 px-4 py-2.5 sm:px-5"
            >
              {(page) => (
                <div className="divide-y divide-[var(--line)]">
                  {page.map((r) => (
                    <div
                      key={r.id}
                      className="flex flex-col gap-2.5 px-4 py-3 transition-colors hover:bg-[var(--surface-2)]/40 sm:flex-row sm:items-center sm:justify-between sm:px-5"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                          <span className="break-words text-sm font-semibold text-[var(--ink)]">
                            {r.name}
                          </span>
                          {r.is_default && (
                            <Badge tone="brand">{t("默认")}</Badge>
                          )}
                        </div>
                        <div className="mt-0.5 break-words text-xs text-[var(--muted)] tabular-nums">
                          {r.description ||
                            `${(r.items || []).length} ${t("项检测")}`}{" "}
                          · {formatDateTime(r.updated_at)}
                        </div>
                      </div>
                      <div className="flex items-center gap-1.5 sm:shrink-0">
                        <button
                          type="button"
                          onClick={() =>
                            navigateTo(`rule/${encodeURIComponent(r.id)}`)
                          }
                          className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium"
                        >
                          <Play className="h-3.5 w-3.5" />
                          {t("使用方案")}
                        </button>
                        <button
                          type="button"
                          onClick={() => deleteRule(r)}
                          className="btn-ghost rounded-lg p-1.5 text-[var(--muted)] hover:text-[var(--bad)]"
                          aria-label={t("删除")}
                        >
                          <Trash2 className="h-4 w-4" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </PagedList>
          </Card>
        ))}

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
    </div>
  );
}
