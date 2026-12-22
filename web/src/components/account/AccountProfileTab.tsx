import React, { useCallback, useEffect, useState } from "react";
import {
  Check,
  CheckCircle2,
  Copy,
  Eye,
  EyeOff,
  KeyRound,
  Link2,
  Loader2,
  Plus,
  RefreshCw,
  Send,
  ShieldCheck,
  Trash2,
  Unlink,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import { copyText, formatDateTime } from "@/lib/format";
import { AlertBanner, Badge, Card, Modal, Select } from "@/components/ui";
import type {
  APITokenCreated,
  APITokenView,
  LinkChallenge,
} from "@/types/api";

export function AccountProfileTab() {
  const { account, authSource, refreshAccount, logout } = useApp();
  const { toast, confirm } = useToast();

  // Profile & Password
  const [displayName, setDisplayName] = useState(account?.name || "");
  const [savingProfile, setSavingProfile] = useState(false);
  const [profileError, setProfileError] = useState("");
  const [currentPwd, setCurrentPwd] = useState("");
  const [newPwd, setNewPwd] = useState("");
  const [confirmPwd, setConfirmPwd] = useState("");
  const [showPwd, setShowPwd] = useState(false);
  const [savingPwd, setSavingPwd] = useState(false);
  const [pwdError, setPwdError] = useState("");

  // Telegram Link (3-step wizard)
  const [tgIdInput, setTgIdInput] = useState("");
  const [challenge, setChallenge] = useState<LinkChallenge | null>(null);
  const [manualCode, setManualCode] = useState("");
  const [tgBusy, setTgBusy] = useState(false);
  const [tgError, setTgError] = useState("");

  // Personal API Tokens
  const [tokens, setTokens] = useState<APITokenView[]>([]);
  const [tokensLoading, setTokensLoading] = useState(false);
  const [createTokenOpen, setCreateTokenOpen] = useState(false);
  const [newTokenName, setNewTokenName] = useState("");
  const [newTokenDays, setNewTokenDays] = useState<number>(90);
  const [creatingToken, setCreatingToken] = useState(false);
  const [tokenFormError, setTokenFormError] = useState("");
  const [createdToken, setCreatedToken] = useState<APITokenCreated | null>(null);
  const [revokingTokenId, setRevokingTokenId] = useState("");

  const loadTokens = useCallback(async () => {
    setTokensLoading(true);
    try {
      const res = await api<{ tokens: APITokenView[] }>("/v1/account/tokens");
      setTokens(res.tokens || []);
    } catch {
      setTokens([]);
    } finally {
      setTokensLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadTokens();
  }, [loadTokens]);

  async function createToken(e: React.FormEvent) {
    e.preventDefault();
    const name = newTokenName.trim();
    if (!name) {
      setTokenFormError(t("请填写 API Token 名称。"));
      return;
    }
    setTokenFormError("");
    setCreatingToken(true);
    try {
      const created = await apiPost<APITokenCreated>("/v1/account/tokens", {
        name,
        expires_in_days: newTokenDays,
      });
      setCreatedToken(created);
      setNewTokenName("");
      setCreateTokenOpen(false);
      await loadTokens();
      toast(t("已创建个人 API Token，请立即复制保存。"), "ok");
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("创建失败");
      setTokenFormError(msg);
      toast(msg, "error");
    } finally {
      setCreatingToken(false);
    }
  }

  async function revokeToken(tok: APITokenView) {
    const ok = await confirm({
      title: t("吊销 API Token「{0}」", tok.name),
      message: t("吊销后使用该 Token 的自动化脚本或接口调用将立即失效。"),
      confirmText: t("确认吊销"),
      danger: true,
    });
    if (!ok) return;
    setRevokingTokenId(tok.id);
    try {
      await apiDel(`/v1/account/tokens/${encodeURIComponent(tok.id)}`);
      toast(t("已吊销 API Token。"), "ok");
      await loadTokens();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("吊销失败"), "error");
    } finally {
      setRevokingTokenId("");
    }
  }

  useEffect(() => {
    setDisplayName(account?.name || "");
    setProfileError("");
  }, [account?.name]);

  useEffect(() => {
    if (authSource !== "password" || account?.telegram_id) return;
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
  }, [authSource, account?.telegram_id]);

  const savedDisplayName = (account?.name || "").trim();
  const profileDirty = displayName.trim() !== savedDisplayName;
  const profileNameEmpty = displayName.trim().length === 0;

  async function saveProfile(e: React.FormEvent) {
    e.preventDefault();
    const clean = displayName.trim();
    if (!clean) {
      setProfileError(t("请输入显示名称。"));
      return;
    }
    setProfileError("");
    setSavingProfile(true);
    try {
      await apiPut("/v1/auth/profile", { name: clean });
      await refreshAccount();
      toast(t("已更新个人资料。"), "ok");
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("更新失败");
      setProfileError(msg);
      toast(msg, "error");
    } finally {
      setSavingProfile(false);
    }
  }

  async function savePassword(e: React.FormEvent) {
    e.preventDefault();
    if (!currentPwd) {
      setPwdError(t("请输入当前密码。"));
      return;
    }
    if (newPwd.length < 8) {
      setPwdError(t("密码长度需至少 8 位。"));
      return;
    }
    if (newPwd !== confirmPwd) {
      setPwdError(t("两次输入的密码不一致。"));
      return;
    }
    setPwdError("");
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
      const msg = err instanceof Error ? err.message : t("修改密码失败");
      setPwdError(msg);
      toast(msg, "error");
    } finally {
      setSavingPwd(false);
    }
  }

  const tgIdTrimmed = tgIdInput.trim();
  const tgIdInvalid = tgIdTrimmed.length > 0 && !/^\d+$/.test(tgIdTrimmed);

  async function startLink(e: React.FormEvent) {
    e.preventDefault();
    if (!/^\d+$/.test(tgIdTrimmed)) {
      setTgError(t("Telegram ID 应为纯数字。"));
      return;
    }
    setTgError("");
    setTgBusy(true);
    try {
      const c = await apiPost<LinkChallenge>("/v1/auth/telegram/link", {
        telegram_id: tgIdTrimmed,
      });
      setChallenge(c);
      toast(t("已生成绑定码，请在 Telegram 机器人中发送确认。"), "ok");
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("生成绑定码失败");
      setTgError(msg);
      toast(msg, "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function checkLinkStatus() {
    setTgError("");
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
      const msg = err instanceof Error ? err.message : t("查询状态失败");
      setTgError(msg);
      toast(msg, "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function finishLink() {
    const codeToUse = (challenge?.code || manualCode).trim();
    if (!codeToUse) {
      setTgError(t("请输入绑定码，或重新生成绑定码。"));
      return;
    }
    setTgError("");
    setTgBusy(true);
    try {
      await apiPost("/v1/auth/telegram/confirm", { code: codeToUse });
      toast(t("Telegram 绑定完成，请重新登录。"), "ok");
      await logout();
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("确认绑定失败");
      setTgError(msg);
      toast(msg, "error");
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

  const tgWizardStep = !challenge ? 1 : challenge.proved ? 3 : 2;
  const pwdDirty = Boolean(currentPwd || newPwd || confirmPwd);
  const pwdMismatch = confirmPwd.length > 0 && newPwd !== confirmPwd;
  const pwdTooShort = newPwd.length > 0 && newPwd.length < 8;
  const avatarLabel = account?.name || account?.username || t("Telegram 用户");
  const avatarChar = Array.from(avatarLabel)[0]?.toUpperCase() || "汐";

  return (
    <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
      {/* Basic Profile */}
      <Card
        title={t("基本信息")}
        subtitle={
          account?.username
            ? `${t("登录名")}: ${account.username}`
            : undefined
        }
        actions={
          profileDirty ? (
            <Badge tone="warn">{t("未保存变更")}</Badge>
          ) : undefined
        }
      >
        <div className="relative mb-5 flex items-center gap-3.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-3.5">
          <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-[var(--brand)] text-base font-semibold text-[var(--brand-on)]">
            {avatarChar}
          </div>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="truncate text-sm font-semibold text-[var(--ink)]">
                {avatarLabel}
              </span>
              <Badge tone={account?.role === "admin" ? "brand" : "neutral"}>
                {account?.role === "admin" ? t("实例管理员") : t("成员")}
              </Badge>
            </div>
            <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-[var(--muted)]">
              {account?.username && (
                <span className="font-mono">@{account.username}</span>
              )}
              {account?.telegram_id && (
                <span className="inline-flex items-center gap-1 font-mono text-[var(--ok)] tabular-nums">
                  <ShieldCheck className="h-3.5 w-3.5" />
                  TG {account.telegram_id}
                </span>
              )}
            </div>
          </div>
        </div>

        <form onSubmit={saveProfile} noValidate className="space-y-4">
          <label className="block space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("显示名称")}</span>
            <input
              type="text"
              required
              aria-invalid={Boolean(profileError) || (profileDirty && profileNameEmpty)}
              value={displayName}
              onChange={(e) => {
                setDisplayName(e.target.value);
                if (profileError) setProfileError("");
              }}
              className="field-input"
            />
          </label>
          {profileError && (
            <p
              role="alert"
              className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
            >
              {profileError}
            </p>
          )}
          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] pt-3.5">
            <span className="text-xs text-[var(--muted)]">
              {profileDirty ? t("有未保存的修改") : t("配置已同步")}
            </span>
            <div className="flex items-center gap-2">
              {profileDirty && (
                <button
                  type="button"
                  disabled={savingProfile}
                  onClick={() => {
                    setDisplayName(account?.name || "");
                    setProfileError("");
                  }}
                  className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
                >
                  {t("放弃更改")}
                </button>
              )}
              <button
                type="submit"
                disabled={savingProfile || !profileDirty || profileNameEmpty}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-1.5 text-xs font-semibold"
              >
                {savingProfile && (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                )}
                {t("保存资料")}
              </button>
            </div>
          </div>
        </form>
      </Card>

      {/* Telegram Account Binding */}
      <Card
        title={
          <span className="inline-flex items-center gap-2">
            <Send className="h-4 w-4 text-[var(--brand)]" />
            {t("Telegram 账号绑定")}
          </span>
        }
        subtitle={t(
          "绑定后可在 Web 与 Telegram 机器人之间同步任务历史、额度、默认配置与常用预设。"
        )}
      >
        {account?.telegram_id ? (
          <div className="space-y-3">
            <div className="flex flex-col gap-3 rounded-xl border border-[var(--ok-line)] bg-[var(--ok-soft)]/70 p-4 sm:flex-row sm:items-center sm:justify-between">
              <div className="flex min-w-0 items-center gap-3">
                <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--surface)] text-[var(--ok)] shadow-[var(--shadow-xs)]">
                  <CheckCircle2 className="h-4 w-4" />
                </span>
                <div className="min-w-0">
                  <div className="text-sm font-semibold text-[var(--ink)]">
                    {t("已绑定 Telegram")}
                  </div>
                  <div className="mt-0.5 break-all font-mono text-xs text-[var(--muted)] tabular-nums">
                    ID: {account.telegram_id}
                  </div>
                </div>
              </div>
              {authSource === "password" && (
                <button
                  type="button"
                  disabled={tgBusy}
                  onClick={unlinkTelegram}
                  className="btn-secondary inline-flex shrink-0 items-center gap-1.5 self-start whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium text-[var(--bad)] sm:self-auto"
                >
                  <Unlink className="h-3.5 w-3.5" />
                  {t("解除绑定")}
                </button>
              )}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 px-3.5 py-2.5 text-xs">
              <span className="text-[var(--ink-2)]">
                {t("巡检异常告警已支持通过 Telegram 私聊送达此绑定账号。")}
              </span>
              <a
                href="#schedules"
                className="font-medium text-[var(--brand-ink)] hover:underline"
              >
                {t("前往定时巡检")}
              </a>
            </div>
          </div>
        ) : authSource !== "password" ? (
          <AlertBanner tone="info">
            {t("请使用独立账号密码登录后再进行 Telegram 绑定或解绑操作。")}
          </AlertBanner>
        ) : (
          <div className="space-y-4">
            <ol
              aria-label={t("Telegram 绑定步骤")}
              className="grid grid-cols-3 gap-1 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/70 p-1"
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
                    className={`flex items-center justify-center gap-1.5 rounded-md px-2 py-1.5 text-xs font-medium transition-colors ${
                      active
                        ? "bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)]"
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

            {tgError && (
              <p
                role="alert"
                className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
              >
                {tgError}
              </p>
            )}

            {!challenge ? (
              <form onSubmit={startLink} className="space-y-3">
                <label className="block space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("你的数字 Telegram ID")}</span>
                  <input
                    type="text"
                    inputMode="numeric"
                    required
                    aria-invalid={tgIdInvalid || undefined}
                    value={tgIdInput}
                    onChange={(e) => {
                      setTgIdInput(e.target.value);
                      if (tgError) setTgError("");
                    }}
                    placeholder={t("可在机器人发送 /start 查看")}
                    className="field-input font-mono tabular-nums"
                  />
                </label>
                {tgIdInvalid && (
                  <p className="text-xs text-[var(--bad)]">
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
                  className={`space-y-2.5 rounded-xl border p-4 ${
                    challenge.proved
                      ? "border-[var(--ok-line)] bg-[var(--ok-soft)]/55"
                      : "border-[var(--line)] bg-[var(--surface-2)]/50"
                  }`}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="font-semibold text-[var(--ink)]">
                      {challenge.proved
                        ? t("机器人已确认身份，请完成绑定")
                        : t("在 Telegram 机器人私聊中发送以下指令")}
                    </span>
                    <Badge dot tone={challenge.proved ? "ok" : "info"}>
                      {challenge.proved ? t("已确认") : t("等待确认")}
                    </Badge>
                  </div>

                  {challenge.code ? (
                    <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface)] px-3 py-2 font-mono text-xs">
                      <code className="min-w-0 break-all text-[var(--ink)]">
                        /link {challenge.code}
                      </code>
                      <button
                        type="button"
                        onClick={async () => {
                          await copyText(`/link ${challenge.code}`);
                          toast(t("已复制绑定指令。"), "ok");
                        }}
                        aria-label={t("复制")}
                        className="btn-ghost shrink-0 rounded-lg p-1.5"
                      >
                        <Copy className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  ) : (
                    <div className="space-y-2">
                      <p className="leading-relaxed text-[var(--muted)]">
                        {t(
                          "页面刷新后不再回显绑定码。若已在机器人确认，请在下方输入之前获取的绑定码，或点击「重新生成」。"
                        )}
                      </p>
                      <input
                        type="text"
                        value={manualCode}
                        onChange={(e) => {
                          setManualCode(e.target.value);
                          if (tgError) setTgError("");
                        }}
                        placeholder={t("输入之前获取的绑定码")}
                        className="field-input font-mono text-xs"
                      />
                    </div>
                  )}

                  <p className="text-xs text-[var(--muted)]">
                    {t("完成绑定后当前会话将失效，需重新登录。")}
                  </p>
                </div>

                <div className="flex flex-wrap items-center gap-2">
                  {!challenge.proved && (
                    <button
                      type="button"
                      disabled={tgBusy}
                      onClick={checkLinkStatus}
                      className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-medium"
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
                    className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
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
                      setTgError("");
                    }}
                    className="btn-ghost rounded-lg px-3 py-2 text-xs font-medium text-[var(--muted)]"
                  >
                    {t("重新生成")}
                  </button>
                </div>
              </div>
            )}
          </div>
        )}
      </Card>

      {/* Password Security */}
      {authSource === "password" && (
        <Card
          title={
            <span className="inline-flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-[var(--brand)]" />
              {t("修改密码")}
            </span>
          }
          actions={
            pwdDirty ? <Badge tone="warn">{t("未保存变更")}</Badge> : undefined
          }
          className="lg:col-span-2"
        >
          <form
            onSubmit={savePassword}
            noValidate
            className="space-y-4"
          >
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
              <div className="space-y-1.5">
                <label
                  htmlFor="account-current-pwd"
                  className="block text-xs font-medium text-[var(--ink-2)]"
                >
                  {t("当前密码")}
                </label>
                <div className="relative">
                  <input
                    id="account-current-pwd"
                    type={showPwd ? "text" : "password"}
                    autoComplete="current-password"
                    required
                    value={currentPwd}
                    onChange={(e) => {
                      setCurrentPwd(e.target.value);
                      if (pwdError) setPwdError("");
                    }}
                    className="field-input pr-14"
                  />
                  <button
                    type="button"
                    aria-pressed={showPwd}
                    aria-label={showPwd ? t("隐藏") : t("显示")}
                    onClick={() => setShowPwd((v) => !v)}
                    className="absolute right-1.5 top-1/2 inline-flex -translate-y-1/2 items-center gap-1 rounded-md px-1.5 py-1 text-xs font-medium text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                  >
                    {showPwd ? (
                      <EyeOff className="h-3.5 w-3.5" />
                    ) : (
                      <Eye className="h-3.5 w-3.5" />
                    )}
                  </button>
                </div>
              </div>
              <div className="space-y-1">
                <label className="block space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("新密码（至少 8 位）")}</span>
                  <input
                    type={showPwd ? "text" : "password"}
                    autoComplete="new-password"
                    required
                    minLength={8}
                    aria-invalid={pwdTooShort || undefined}
                    value={newPwd}
                    onChange={(e) => {
                      setNewPwd(e.target.value);
                      if (pwdError) setPwdError("");
                    }}
                    className="field-input"
                  />
                </label>
                {pwdTooShort && (
                  <p className="text-xs text-[var(--warn)]">
                    {t("密码长度需至少 8 位。")}
                  </p>
                )}
              </div>
              <div className="space-y-1">
                <label className="block space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("确认新密码")}</span>
                  <input
                    type={showPwd ? "text" : "password"}
                    autoComplete="new-password"
                    required
                    minLength={8}
                    aria-invalid={pwdMismatch || undefined}
                    value={confirmPwd}
                    onChange={(e) => {
                      setConfirmPwd(e.target.value);
                      if (pwdError) setPwdError("");
                    }}
                    className="field-input"
                  />
                </label>
                {pwdMismatch && (
                  <p className="text-xs text-[var(--bad)]">
                    {t("两次输入的密码不一致。")}
                  </p>
                )}
              </div>
            </div>

            {pwdError && (
              <p
                role="alert"
                className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
              >
                {pwdError}
              </p>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] pt-3.5">
              <span className="text-xs text-[var(--muted)]">
                {pwdDirty ? t("有未保存的修改") : ""}
              </span>
              <div className="flex items-center gap-2">
                {pwdDirty && (
                  <button
                    type="button"
                    disabled={savingPwd}
                    onClick={() => {
                      setCurrentPwd("");
                      setNewPwd("");
                      setConfirmPwd("");
                      setPwdError("");
                    }}
                    className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
                  >
                    {t("放弃更改")}
                  </button>
                )}
                <button
                  type="submit"
                  disabled={savingPwd || !pwdDirty || pwdTooShort || pwdMismatch}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-1.5 text-xs font-semibold"
                >
                  {savingPwd && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  {t("更新密码")}
                </button>
              </div>
            </div>
          </form>
        </Card>
      )}

      {/* Personal Self-Service API Tokens */}
      <Card
        title={
          <span className="inline-flex items-center gap-2">
            <KeyRound className="h-4 w-4 text-[var(--brand)]" />
            {t("个人 API Token")}
          </span>
        }
        subtitle={t(
          "用于 CLI / 脚本通过 Authorization: Bearer <token> 调用接口。明文仅在创建时展示一次。"
        )}
        actions={
          <button
            type="button"
            onClick={() => {
              setNewTokenName("");
              setNewTokenDays(90);
              setTokenFormError("");
              setCreateTokenOpen(true);
            }}
            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
          >
            <Plus className="h-3.5 w-3.5" />
            {t("创建 API Token")}
          </button>
        }
        className="lg:col-span-2"
      >
        {createdToken && (
          <div className="mb-4 space-y-2.5 rounded-xl border border-[var(--ok-line)] bg-[var(--ok-soft)]/55 p-4 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-semibold text-[var(--ink)]">
                {t("新 API Token 已生成（仅展示这一次）")}：{createdToken.name}
              </span>
              <button
                type="button"
                onClick={() => setCreatedToken(null)}
                className="btn-ghost rounded-lg px-2 py-1 text-xs text-[var(--muted)]"
              >
                {t("我已保存，关闭提示")}
              </button>
            </div>
            <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface)] px-3 py-2 font-mono text-xs">
              <code className="min-w-0 break-all text-[var(--ink)]">
                {createdToken.token}
              </code>
              <button
                type="button"
                onClick={async () => {
                  const ok = await copyText(createdToken.token);
                  toast(
                    ok ? t("已复制 API Token 明文。") : t("复制失败"),
                    ok ? "ok" : "error"
                  );
                }}
                className="btn-primary inline-flex shrink-0 items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-semibold"
              >
                <Copy className="h-3.5 w-3.5" />
                {t("复制明文")}
              </button>
            </div>
            <p className="text-xs text-[var(--muted)]">
              {t("请妥善保存此明文 Token，关闭后系统仅保留前缀与哈希值，无法再次查看。")}
            </p>
          </div>
        )}

        {tokensLoading ? (
          <div className="flex items-center gap-2 py-4 text-xs text-[var(--muted)]">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            {t("正在加载 API Token…")}
          </div>
        ) : tokens.length === 0 ? (
          <div className="rounded-xl border border-dashed border-[var(--line-strong)] py-6 text-center text-xs text-[var(--muted)]">
            {t("尚未创建个人 API Token。")}
          </div>
        ) : (
          <div className="divide-y divide-[var(--line)] rounded-xl border border-[var(--line)]">
            {tokens.map((tok) => {
              const statusText = tok.revoked_at
                ? t("已吊销")
                : tok.expired
                  ? t("已过期")
                  : t("有效");
              const tone = tok.revoked_at
                ? "neutral"
                : tok.expired
                  ? "warn"
                  : "ok";
              return (
                <div
                  key={tok.id}
                  className="flex flex-col gap-2 px-4 py-3 text-xs sm:flex-row sm:items-center sm:justify-between"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold text-[var(--ink)]">
                        {tok.name}
                      </span>
                      <code className="rounded-md bg-[var(--surface-2)] px-2 py-0.5 font-mono text-[11px] text-[var(--ink-2)]">
                        {tok.token_prefix}…
                      </code>
                      <Badge tone={tone} dot>
                        {statusText}
                      </Badge>
                    </div>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                      <span>
                        {t("创建于")} {formatDateTime(tok.created_at)}
                      </span>
                      <span>
                        {tok.expires_at
                          ? `${t("到期于")} ${formatDateTime(tok.expires_at)}`
                          : t("永不过期")}
                      </span>
                      <span>
                        {tok.last_used_at
                          ? `${t("最近使用")} ${formatDateTime(tok.last_used_at)}`
                          : t("尚未使用")}
                      </span>
                    </div>
                  </div>
                  {tok.active && (
                    <button
                      type="button"
                      disabled={revokingTokenId === tok.id}
                      onClick={() => revokeToken(tok)}
                      className="btn-secondary inline-flex shrink-0 items-center gap-1 self-start rounded-lg px-3 py-1.5 text-xs font-medium text-[var(--bad)] sm:self-auto"
                    >
                      {revokingTokenId === tok.id ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Trash2 className="h-3.5 w-3.5" />
                      )}
                      {t("吊销")}
                    </button>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </Card>

      <Modal
        open={createTokenOpen}
        onClose={() => setCreateTokenOpen(false)}
        title={t("创建个人 API Token")}
        size="sm"
        footer={
          <>
            <button
              type="button"
              onClick={() => setCreateTokenOpen(false)}
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="create-api-token-form"
              disabled={creatingToken}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {creatingToken && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("生成 Token")}
            </button>
          </>
        }
      >
        <form
          id="create-api-token-form"
          onSubmit={createToken}
          noValidate
          className="space-y-3"
        >
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("Token 名称（用于识别用途）")}</span>
            <input
              type="text"
              required
              maxLength={64}
              aria-invalid={Boolean(tokenFormError)}
              value={newTokenName}
              onChange={(e) => {
                setNewTokenName(e.target.value);
                if (tokenFormError) setTokenFormError("");
              }}
              placeholder={t("例如：CI 脚本 / 本地 CLI")}
              className="field-input"
            />
          </label>
          {tokenFormError && (
            <p
              role="alert"
              className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
            >
              {tokenFormError}
            </p>
          )}
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("有效期")}</span>
            <Select<number>
              ariaLabel={t("有效期")}
              value={newTokenDays}
              onChange={setNewTokenDays}
              options={[
                { value: 30, label: t("30 天") },
                { value: 90, label: t("90 天") },
                { value: 180, label: t("180 天") },
                { value: 365, label: t("365 天") },
                { value: 0, label: t("永不过期") },
              ]}
            />
          </label>
        </form>
      </Modal>
    </div>
  );
}
