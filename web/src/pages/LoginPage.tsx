import React, { useState } from "react";
import {
  Eye,
  EyeOff,
  Globe,
  Loader2,
  Moon,
  ShieldCheck,
  Sun,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { apiPost, ApiError } from "@/lib/api";
import { haptic } from "@/lib/telegram";

export function LoginPage() {
  const { enterWorkspace, loginHint, theme, toggleTheme, lang, toggleLang } =
    useApp();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [showPwd, setShowPwd] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (submitting) return;
    setSubmitting(true);
    setError("");
    try {
      await apiPost("/v1/auth/login", {
        username: username.trim(),
        password,
      });
      setPassword("");
      await enterWorkspace();
    } catch (err) {
      haptic("error");
      if (err instanceof ApiError && err.status === 401) {
        setError(t("账号或密码不正确。"));
      } else {
        setError(
          err instanceof Error ? err.message : t("登录失败，请稍后重试。")
        );
      }
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="tide-backdrop relative flex min-h-screen flex-col items-center justify-center overflow-hidden bg-[var(--bg)] px-4 py-12">
      {/* Frosted floating top-right utility bar */}
      <div className="nav-glass fixed right-4 top-4 z-10 flex items-center gap-1 rounded-full border border-[var(--line)] p-1 shadow-[var(--shadow-xs)]">
        <button
          type="button"
          onClick={toggleLang}
          className="btn-ghost inline-flex h-8 items-center gap-1.5 rounded-full px-3 text-xs font-medium"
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
      </div>

      <div className="w-full max-w-[408px]">
        {/* Modern luminous brand lockup */}
        <a
          href="/"
          className="mb-7 flex flex-col items-center gap-2.5 text-center"
        >
          <div className="relative">
            <div
              aria-hidden="true"
              className="absolute -inset-2 rounded-2xl opacity-55 blur-xl"
              style={{
                background:
                  "linear-gradient(135deg, var(--brand-soft), color-mix(in srgb, var(--brand-2) 22%, transparent))",
              }}
            />
            <img
              src="/assets/mark.svg"
              alt=""
              width={44}
              height={44}
              className="relative h-11 w-11 rounded-2xl shadow-[var(--shadow-sm)]"
            />
          </div>
          <div>
            <div className="text-base font-bold tracking-tight text-[var(--ink)]">
              Shione
            </div>
            <div className="text-xs text-[var(--muted)]">
              {t("汐音工作台")}
            </div>
          </div>
        </a>

        {/* Luminous consumer-grade login card */}
        <div className="card-surface rounded-3xl p-6 shadow-[var(--shadow-md)] sm:p-8">
          <div className="text-center">
            <h1 className="text-xl font-bold tracking-tight text-[var(--ink)]">
              {t("登录汐音")}
            </h1>
            <p className="mt-1.5 text-[13px] leading-relaxed text-[var(--muted)]">
              {t("输入管理员或成员账号，进入代理节点测速工作台。")}
            </p>
          </div>

          {loginHint && (
            <div
              role="status"
              className="mt-5 rounded-2xl border border-[var(--info-line)] bg-[var(--info-soft)] px-3.5 py-2.5 text-xs leading-relaxed text-[var(--ink)]"
            >
              {loginHint}
            </div>
          )}

          <form onSubmit={onSubmit} className="mt-6 space-y-4">
            <div className="space-y-1.5">
              <label
                htmlFor="login-username"
                className="block text-xs font-semibold text-[var(--ink-2)]"
              >
                {t("账号")}
              </label>
              <input
                id="login-username"
                name="username"
                type="text"
                autoComplete="username"
                autoCapitalize="off"
                spellCheck={false}
                autoFocus
                required
                aria-invalid={Boolean(error)}
                value={username}
                onChange={(e) => {
                  setUsername(e.target.value);
                  if (error) setError("");
                }}
                className="field-input py-2.5"
                placeholder={t("输入登录用户名")}
              />
            </div>

            <div className="space-y-1.5">
              <label
                htmlFor="login-password"
                className="block text-xs font-semibold text-[var(--ink-2)]"
              >
                {t("密码")}
              </label>
              <div className="relative">
                <input
                  id="login-password"
                  name="password"
                  type={showPwd ? "text" : "password"}
                  autoComplete="current-password"
                  required
                  aria-invalid={Boolean(error)}
                  value={password}
                  onChange={(e) => {
                    setPassword(e.target.value);
                    if (error) setError("");
                  }}
                  className="field-input py-2.5 pr-16"
                  placeholder="••••••••"
                />
                <button
                  type="button"
                  aria-pressed={showPwd}
                  onClick={() => setShowPwd((v) => !v)}
                  className="absolute right-2 top-1/2 inline-flex -translate-y-1/2 items-center gap-1 rounded-lg px-2 py-1 text-[11px] font-medium text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                >
                  {showPwd ? (
                    <>
                      <EyeOff className="h-3.5 w-3.5" />
                      {t("隐藏")}
                    </>
                  ) : (
                    <>
                      <Eye className="h-3.5 w-3.5" />
                      {t("显示")}
                    </>
                  )}
                </button>
              </div>
            </div>

            {error && (
              <p
                role="alert"
                className="rounded-xl border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3.5 py-2.5 text-xs font-medium text-[var(--bad)]"
              >
                {error}
              </p>
            )}

            <button
              type="submit"
              disabled={submitting}
              className="btn-primary mt-1 flex w-full items-center justify-center gap-2 rounded-xl px-4 py-2.5 text-sm font-semibold"
            >
              {submitting && <Loader2 className="h-4 w-4 animate-spin" />}
              {t("登录")}
            </button>
          </form>

          <div className="mt-6 flex items-start gap-2.5 border-t border-[var(--line)] pt-4 text-[11.5px] leading-relaxed text-[var(--muted)]">
            <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-[var(--brand)]" />
            <span>
              {t("没有账号？")} {t("请联系实例管理员开通或重置密码。")}
            </span>
          </div>
        </div>
      </div>
    </div>
  );
}
