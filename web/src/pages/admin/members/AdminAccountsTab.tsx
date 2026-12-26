import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  KeyRound,
  Loader2,
  MoreHorizontal,
  Shield,
  Trash2,
  UserCheck,
  UserCog,
  UserPlus,
  UserX,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import { formatDateTime } from "@/lib/format";
import {
  Badge,
  Card,
  DropdownMenu,
  type DropdownMenuItem,
  LimitsEditor,
  Modal,
  SearchInput,
  Select,
  Toggle,
} from "@/components/ui";
import type { Account, APITokenView, GroupLimits } from "@/types/api";

export function AdminAccountsTab() {
  const { account: selfAccount } = useApp();
  const { toast, confirm } = useToast();

  const [accounts, setAccounts] = useState<Account[]>([]);
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("all");

  const [createOpen, setCreateOpen] = useState(false);
  const [newUser, setNewUser] = useState({
    username: "",
    name: "",
    password: "",
    grant: true,
  });
  const [resetTarget, setResetTarget] = useState<Account | null>(null);
  const [resetPwd, setResetPwd] = useState("");
  const [limitsTarget, setLimitsTarget] = useState<Account | null>(null);
  const [limitsDraft, setLimitsDraft] = useState<GroupLimits>({
    tasks: -1,
    download_bytes: -1,
    upload_bytes: -1,
  });
  const [tokensTarget, setTokensTarget] = useState<Account | null>(null);
  const [userTokens, setUserTokens] = useState<APITokenView[]>([]);
  const [userTokensLoading, setUserTokensLoading] = useState(false);
  const [revokingTokenId, setRevokingTokenId] = useState("");
  const [modalSaving, setModalSaving] = useState(false);
  const [modalError, setModalError] = useState("");

  const loadAccounts = useCallback(async () => {
    setLoading(true);
    try {
      const list = (await api<Account[]>("/v1/admin/accounts")) || [];
      setAccounts(list);
    } catch {
      setAccounts([]);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadAccounts();
  }, [loadAccounts]);

  const filteredAccounts = useMemo(() => {
    const q = search.trim().toLowerCase();
    return accounts.filter((acc) => {
      if (filter === "admin" && acc.role !== "admin") return false;
      if (filter === "authorized" && !acc.authorized) return false;
      if (filter === "revoked" && acc.authorized) return false;
      if (q) {
        const hay = [acc.name, acc.username, acc.id, acc.telegram_id]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [accounts, search, filter]);

  async function createAccount(e: React.FormEvent) {
    e.preventDefault();
    if (newUser.password.length < 8) {
      setModalError(t("密码长度需至少 8 位。"));
      return;
    }
    setModalError("");
    setModalSaving(true);
    try {
      await apiPost("/v1/admin/accounts", newUser);
      setCreateOpen(false);
      setNewUser({ username: "", name: "", password: "", grant: true });
      toast(t("已创建新账号。"), "ok");
      await loadAccounts();
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("创建账号失败");
      setModalError(msg);
      toast(msg, "error");
    } finally {
      setModalSaving(false);
    }
  }

  async function resetPassword(e: React.FormEvent) {
    e.preventDefault();
    if (!resetTarget) return;
    if (resetPwd.length < 8) {
      setModalError(t("密码长度需至少 8 位。"));
      return;
    }
    setModalError("");
    setModalSaving(true);
    try {
      await apiPost(
        `/v1/admin/accounts/${encodeURIComponent(resetTarget.id)}/reset`,
        { password: resetPwd }
      );
      setResetTarget(null);
      setResetPwd("");
      toast(t("已重置该账号密码。"), "ok");
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("重置密码失败");
      setModalError(msg);
      toast(msg, "error");
    } finally {
      setModalSaving(false);
    }
  }

  async function openUserLimits(acc: Account) {
    setModalError("");
    setLimitsTarget(acc);
    try {
      const lim = await api<GroupLimits>(
        `/v1/admin/users/${encodeURIComponent(acc.id)}/limits`
      );
      setLimitsDraft(lim);
    } catch {
      setLimitsDraft({ tasks: -1, download_bytes: -1, upload_bytes: -1 });
    }
  }

  async function saveUserLimits(e: React.FormEvent) {
    e.preventDefault();
    if (!limitsTarget) return;
    setModalError("");
    setModalSaving(true);
    try {
      await apiPut(
        `/v1/admin/users/${encodeURIComponent(limitsTarget.id)}/limits`,
        {
          tasks: limitsDraft.tasks,
          download_bytes: limitsDraft.download_bytes,
          upload_bytes: limitsDraft.upload_bytes,
        }
      );
      setLimitsTarget(null);
      toast(t("已保存个人月度额度。"), "ok");
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("保存额度失败");
      setModalError(msg);
      toast(msg, "error");
    } finally {
      setModalSaving(false);
    }
  }

  async function openUserTokens(acc: Account) {
    setTokensTarget(acc);
    setUserTokensLoading(true);
    try {
      const res = await api<{ tokens: APITokenView[] }>(
        `/v1/admin/users/${encodeURIComponent(acc.id)}/tokens`
      );
      setUserTokens(res.tokens || []);
    } catch (err) {
      setUserTokens([]);
      toast(err instanceof Error ? err.message : t("加载 Token 失败"), "error");
    } finally {
      setUserTokensLoading(false);
    }
  }

  async function adminRevokeToken(tok: APITokenView) {
    if (!tokensTarget) return;
    const ok = await confirm({
      title: t("吊销「{0}」的 API Token", tokensTarget.name || tokensTarget.id),
      message: t("将立即吊销 Token「{0}」，吊销后不可恢复。", tok.name),
      confirmText: t("确认吊销"),
      danger: true,
    });
    if (!ok) return;
    setRevokingTokenId(tok.id);
    try {
      await apiDel(
        `/v1/admin/users/${encodeURIComponent(tokensTarget.id)}/tokens/${encodeURIComponent(tok.id)}`
      );
      toast(t("已吊销该用户的 API Token。"), "ok");
      await openUserTokens(tokensTarget);
    } catch (err) {
      toast(err instanceof Error ? err.message : t("吊销失败"), "error");
    } finally {
      setRevokingTokenId("");
    }
  }

  async function toggleGrant(acc: Account) {
    try {
      await apiPost(
        `/v1/admin/users/${encodeURIComponent(acc.id)}/${
          acc.authorized ? "revoke" : "grant"
        }`
      );
      toast(
        acc.authorized ? t("已停用测试权限。") : t("已开通测试权限。"),
        "ok"
      );
      await loadAccounts();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("操作失败"), "error");
    }
  }

  async function toggleRole(acc: Account) {
    const nextRole = acc.role === "admin" ? "user" : "admin";
    const ok = await confirm({
      title:
        nextRole === "admin"
          ? t("提升「{0}」为实例管理员？", acc.name)
          : t("将「{0}」降为普通成员？", acc.name),
      confirmText: t("确认变更"),
    });
    if (!ok) return;
    try {
      await apiPut(`/v1/admin/accounts/${encodeURIComponent(acc.id)}/role`, {
        role: nextRole,
      });
      toast(t("已更新账号角色。"), "ok");
      await loadAccounts();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("更新角色失败"), "error");
    }
  }

  return (
    <>
      <Card
        title={t("用户与权限")}
        subtitle={t("管理实例成员的访问权限、角色与月度配额。")}
        actions={
          <button
            type="button"
            onClick={() => {
              setModalError("");
              setCreateOpen(true);
            }}
            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
          >
            <UserPlus className="h-3.5 w-3.5" />
            {t("新建账号")}
          </button>
        }
        noPadding
      >
        {accounts.length > 0 && (
          <div className="flex flex-col gap-2.5 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-5 py-3.5 sm:flex-row sm:items-center sm:px-6">
            <SearchInput
              value={search}
              onChange={setSearch}
              size="sm"
              placeholder={t("搜索名称、用户名、账号 ID 或 Telegram ID…")}
              containerClassName="min-w-0 flex-1"
            />
            <Select
              ariaLabel={t("筛选账号状态")}
              value={filter}
              onChange={setFilter}
              minMenuWidth={136}
              className="w-full py-1.5 text-xs sm:w-36"
              options={[
                { value: "all", label: t("全部账号") },
                { value: "admin", label: t("仅管理员") },
                { value: "authorized", label: t("仅已授权") },
                { value: "revoked", label: t("仅已停用") },
              ]}
            />
          </div>
        )}

        {loading ? (
          <div className="p-5 text-xs text-[var(--muted)]">{t("加载中…")}</div>
        ) : filteredAccounts.length === 0 ? (
          <div className="p-6 text-center text-xs text-[var(--muted)]">
            {t("没有符合筛选条件的账号。")}
          </div>
        ) : (
          <div className="divide-y divide-[var(--line)]">
            {filteredAccounts.map((acc) => {
              const display = acc.name || acc.username || acc.id;
              const initial = Array.from(display)[0]?.toUpperCase() || "U";
              const isSelf = acc.id === selfAccount?.id;
              const metaParts: string[] = [];
              if (acc.username) metaParts.push(`@${acc.username}`);
              if (acc.telegram_id) metaParts.push(`TG ${acc.telegram_id}`);
              if (acc.role !== "admin") metaParts.push(t("成员"));

              const menuItems: DropdownMenuItem[] = [
                {
                  id: "tokens",
                  label: "API Token",
                  icon: <Shield className="h-3.5 w-3.5" />,
                  onSelect: () => openUserTokens(acc),
                },
              ];
              if (acc.username) {
                menuItems.push({
                  id: "reset-pwd",
                  label: t("重置密码"),
                  icon: <KeyRound className="h-3.5 w-3.5" />,
                  onSelect: () => {
                    setModalError("");
                    setResetTarget(acc);
                    setResetPwd("");
                  },
                });
              }
              if (!isSelf) {
                menuItems.push(
                  {
                    id: "toggle-role",
                    label:
                      acc.role === "admin" ? t("降为成员") : t("设为管理员"),
                    icon: <UserCog className="h-3.5 w-3.5" />,
                    dividerBefore: true,
                    onSelect: () => toggleRole(acc),
                  },
                  {
                    id: "toggle-grant",
                    label: acc.authorized ? t("停用") : t("授权"),
                    icon: acc.authorized ? (
                      <UserX className="h-3.5 w-3.5" />
                    ) : (
                      <UserCheck className="h-3.5 w-3.5" />
                    ),
                    tone: acc.authorized ? "danger" : "default",
                    onSelect: () => toggleGrant(acc),
                  }
                );
              }

              return (
                <div
                  key={acc.id}
                  className="flex flex-col gap-2.5 px-5 py-3.5 text-xs transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:justify-between sm:px-6"
                >
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    <span
                      aria-hidden="true"
                      className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-xs font-semibold ${
                        acc.role === "admin"
                          ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "bg-[var(--surface-2)] text-[var(--ink-2)]"
                      }`}
                    >
                      {initial}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="break-words text-sm font-semibold text-[var(--ink)]">
                          {display}
                        </span>
                        <Badge dot tone={acc.authorized ? "ok" : "bad"}>
                          {acc.authorized ? t("已授权") : t("已停用")}
                        </Badge>
                        {acc.role === "admin" && (
                          <Badge tone="brand">{t("管理员")}</Badge>
                        )}
                      </div>
                      {metaParts.length > 0 && (
                        <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-[11.5px] text-[var(--muted)] tabular-nums">
                          {metaParts.map((part, idx) => (
                            <React.Fragment key={`${part}-${idx}`}>
                              {idx > 0 && <span aria-hidden="true">·</span>}
                              <span className="break-all font-mono">
                                {part}
                              </span>
                            </React.Fragment>
                          ))}
                        </div>
                      )}
                    </div>
                  </div>
                  <div className="flex items-center justify-end gap-1.5 sm:shrink-0">
                    <button
                      type="button"
                      onClick={() => openUserLimits(acc)}
                      className="btn-secondary whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium"
                    >
                      {t("额度")}
                    </button>
                    <DropdownMenu
                      ariaLabel={t("更多操作")}
                      minWidth={168}
                      items={menuItems}
                      trigger={
                        <span className="btn-ghost inline-flex h-7 w-7 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]">
                          <MoreHorizontal className="h-4 w-4" />
                        </span>
                      }
                    />
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </Card>

      <Modal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        title={t("新建成员账号")}
        size="sm"
        footer={
          <>
            <button
              type="button"
              onClick={() => setCreateOpen(false)}
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="create-acc-form"
              disabled={modalSaving}
              className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {t("创建账号")}
            </button>
          </>
        }
      >
        <form id="create-acc-form" onSubmit={createAccount} className="space-y-3">
          {modalError && (
            <p
              role="alert"
              className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
            >
              {modalError}
            </p>
          )}
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("登录用户名")}</span>
            <input
              type="text"
              required
              value={newUser.username}
              onChange={(e) => {
                setNewUser((p) => ({ ...p, username: e.target.value }));
                if (modalError) setModalError("");
              }}
              className="field-input"
            />
          </label>
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("显示名称")}</span>
            <input
              type="text"
              value={newUser.name}
              onChange={(e) =>
                setNewUser((p) => ({ ...p, name: e.target.value }))
              }
              className="field-input"
            />
          </label>
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("初始密码（至少 8 位）")}</span>
            <input
              type="password"
              required
              minLength={8}
              value={newUser.password}
              onChange={(e) => {
                setNewUser((p) => ({ ...p, password: e.target.value }));
                if (modalError) setModalError("");
              }}
              className="field-input"
            />
          </label>
          <Toggle
            checked={newUser.grant}
            onChange={(v) => setNewUser((p) => ({ ...p, grant: v }))}
            label={t("创建后立即开通测试权限")}
          />
        </form>
      </Modal>

      <Modal
        open={Boolean(resetTarget)}
        onClose={() => setResetTarget(null)}
        title={t("重置密码")}
        subtitle={resetTarget?.name || resetTarget?.username}
        size="sm"
        footer={
          <>
            <button
              type="button"
              onClick={() => setResetTarget(null)}
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="reset-pwd-form"
              disabled={modalSaving}
              className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {t("确认重置")}
            </button>
          </>
        }
      >
        <form id="reset-pwd-form" onSubmit={resetPassword} className="space-y-3">
          {modalError && (
            <p
              role="alert"
              className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
            >
              {modalError}
            </p>
          )}
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("新密码（至少 8 位）")}</span>
            <input
              type="password"
              required
              minLength={8}
              value={resetPwd}
              onChange={(e) => {
                setResetPwd(e.target.value);
                if (modalError) setModalError("");
              }}
              className="field-input"
            />
          </label>
        </form>
      </Modal>

      <Modal
        open={Boolean(limitsTarget)}
        onClose={() => setLimitsTarget(null)}
        title={t("设置个人月度额度")}
        subtitle={limitsTarget?.name || limitsTarget?.username}
        size="md"
        footer={
          <>
            <button
              type="button"
              onClick={() => setLimitsTarget(null)}
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="user-limits-form"
              disabled={modalSaving}
              className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {t("保存额度")}
            </button>
          </>
        }
      >
        <form id="user-limits-form" onSubmit={saveUserLimits} className="space-y-3">
          {modalError && (
            <p
              role="alert"
              className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
            >
              {modalError}
            </p>
          )}
          <LimitsEditor value={limitsDraft} onChange={setLimitsDraft} />
        </form>
      </Modal>

      <Modal
        open={Boolean(tokensTarget)}
        onClose={() => setTokensTarget(null)}
        title={t("用户 API Token 管理")}
        subtitle={tokensTarget?.name || tokensTarget?.username || tokensTarget?.id}
        size="md"
      >
        {userTokensLoading ? (
          <div className="flex items-center justify-center gap-2 py-6 text-xs text-[var(--muted)]">
            <Loader2 className="h-4 w-4 animate-spin" />
            {t("正在加载 API Token…")}
          </div>
        ) : userTokens.length === 0 ? (
          <div className="py-6 text-center text-xs text-[var(--muted)]">
            {t("该用户尚未创建任何个人 API Token。")}
          </div>
        ) : (
          <div className="max-h-72 divide-y divide-[var(--line)] overflow-y-auto rounded-xl border border-[var(--line)]">
            {userTokens.map((tok) => {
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
                  className="flex items-center justify-between gap-3 px-4 py-3 text-xs"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold text-[var(--ink)]">
                        {tok.name}
                      </span>
                      <code className="rounded bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--ink-2)]">
                        {tok.token_prefix}…
                      </code>
                      <Badge tone={tone} dot>
                        {statusText}
                      </Badge>
                    </div>
                    <div className="flex flex-wrap gap-x-3 text-[11px] text-[var(--muted)] tabular-nums">
                      <span>
                        {t("创建于")} {formatDateTime(tok.created_at)}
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
                      onClick={() => adminRevokeToken(tok)}
                      className="btn-secondary inline-flex shrink-0 items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--bad)]"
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
      </Modal>
    </>
  );
}
