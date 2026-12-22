import React, { useState } from "react";
import {
  Eye,
  EyeOff,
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
    <div className="relative flex min-h-[100dvh] flex-col items-center justify-center overflow-hidden bg-[var(--bg)] px-4 py-12">
      {/* Subtle precision ambient top accent */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 h-56 opacity-40"
        style={{
          background:
            "radial-gradient(60% 100% at 50% 0%, var(--brand-soft), transparent 72%)",
        }}
      />

      {/* Minimal top-right utility controls */}
      <div className="absolute right-4 top-4 z-10 flex items-center gap-1">
        <button
          type="button"
          onClick={toggleLang}
          className="btn-ghost inline-flex h-8 items-center rounded-lg px-2.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
        >
          {lang === "en" ? "中文" : "EN"}
        </button>
        <button
          type="button"
          onClick={toggleTheme}
          aria-label={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
          className="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
        >
          {theme === "dark" ? (
            <Sun className="h-4 w-4" />
          ) : (
            <Moon className="h-4 w-4" />
          )}
        </button>
      </div>

      <div className="relative z-10 w-full max-w-[420px]">
        <div className="mb-6 flex flex-col items-center gap-3 text-center">
          <a
            href="/"
            className="inline-flex h-12 w-12 items-center justify-center rounded-2xl border border-[var(--line-strong)] bg-[var(--surface)] shadow-[var(--shadow-sm)] transition-transform hover:scale-[1.03]"
          >
            <img
              src="/assets/mark.svg"
              alt=""
              width={32}
              height={32}
              className="h-8 w-8 rounded-lg"
            />
          </a>
          <div>
            <h1 className="text-2xl font-semibold tracking-tight text-[var(--ink)]">
              {t("登录汐音")}
            </h1>
            <p className="mt-1 text-xs text-[var(--muted)]">
              {t("汐音工作台")}
            </p>
          </div>
          <div className="flex flex-wrap items-center justify-center gap-1.5 text-[11px] text-[var(--muted)]">
            <span className="rounded-md border border-[var(--line)] bg-[var(--surface)]/80 px-2 py-0.5">
              {t("离线自包含")}
            </span>
            <span className="rounded-md border border-[var(--line)] bg-[var(--surface)]/80 px-2 py-0.5">
              {t("多后端测速")}
            </span>
            <span className="rounded-md border border-[var(--line)] bg-[var(--surface)]/80 px-2 py-0.5">
              {t("订阅与巡检")}
            </span>
          </div>
        </div>

        <div className="card-surface rounded-2xl p-6 sm:p-7">
          {loginHint && (
            <div
              role="status"
              className="mb-4 rounded-xl border border-[var(--info-line)] bg-[var(--info-soft)] px-3.5 py-2.5 text-xs leading-relaxed text-[var(--ink)]"
            >
              {loginHint}
            </div>
          )}

          <form onSubmit={onSubmit} className="space-y-4">
            <div className="space-y-1.5">
              <label
                htmlFor="login-username"
                className="block text-xs font-medium text-[var(--ink-2)]"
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
                required
                aria-invalid={Boolean(error)}
                aria-describedby={error ? "login-error" : undefined}
                value={username}
                onChange={(e) => {
                  setUsername(e.target.value);
                  if (error) setError("");
                }}
                className="field-input"
                placeholder={t("输入登录用户名")}
              />
            </div>

            <div className="space-y-1.5">
              <label
                htmlFor="login-password"
                className="block text-xs font-medium text-[var(--ink-2)]"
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
                  aria-describedby={error ? "login-error" : undefined}
                  value={password}
                  onChange={(e) => {
                    setPassword(e.target.value);
                    if (error) setError("");
                  }}
                  className="field-input pr-16"
                  placeholder="••••••••"
                />
                <button
                  type="button"
                  aria-pressed={showPwd}
                  aria-label={showPwd ? t("隐藏") : t("显示")}
                  onClick={() => setShowPwd((v) => !v)}
                  className="absolute right-1.5 top-1/2 inline-flex -translate-y-1/2 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                >
                  {showPwd ? (
                    <>
                      <EyeOff className="h-3.5 w-3.5" />
                      <span>{t("隐藏")}</span>
                    </>
                  ) : (
                    <>
                      <Eye className="h-3.5 w-3.5" />
                      <span>{t("显示")}</span>
                    </>
                  )}
                </button>
              </div>
            </div>

            {error && (
              <p
                id="login-error"
                role="alert"
                className="rounded-xl border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3.5 py-2.5 text-xs font-medium text-[var(--bad)]"
              >
                {error}
              </p>
            )}

            <button
              type="submit"
              disabled={submitting}
              className="btn-primary flex w-full items-center justify-center gap-2 rounded-lg px-4 py-2.5 text-sm font-semibold"
            >
              {submitting && <Loader2 className="h-4 w-4 animate-spin" />}
              {t("登录")}
            </button>
          </form>

          <div className="mt-5 flex items-start gap-2 border-t border-[var(--line)] pt-4 text-xs leading-relaxed text-[var(--muted)]">
            <ShieldCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--muted)]" />
            <span>
              {t("没有账号？")} {t("请联系实例管理员开通或重置密码。")}
            </span>
          </div>
        </div>
      </div>
    </div>
  );
}
