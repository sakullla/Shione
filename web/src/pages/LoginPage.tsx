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
import { ShioneHeroArt, StarGlint } from "@/components/AnimeVisuals";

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
    <div className="tide-backdrop relative flex min-h-[100dvh] flex-col items-center justify-center overflow-hidden bg-[var(--bg)] px-4 pb-10 pt-20 sm:px-6">
      {/* Frosted floating top-right utility bar */}
      <div className="nav-glass absolute right-4 top-4 z-10 flex items-center gap-1 rounded-full border border-[var(--line-strong)] p-1 shadow-[var(--shadow-xs)]">
        <button
          type="button"
          onClick={toggleLang}
          className="btn-ghost inline-flex h-8 items-center gap-1.5 rounded-full px-3 text-xs font-semibold"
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
            <Sun className="h-4 w-4 text-amber-300" />
          ) : (
            <Moon className="h-4 w-4 text-indigo-500" />
          )}
        </button>
      </div>

      <div className="w-full max-w-[420px] lg:max-w-[940px]">
        {/* Mobile compact brand lockup */}
        <a
          href="/"
          className="mb-6 flex flex-col items-center gap-2.5 text-center lg:hidden"
        >
          <div className="relative">
            <div
              aria-hidden="true"
              className="absolute -inset-2.5 rounded-3xl opacity-60 blur-xl"
              style={{
                background:
                  "linear-gradient(135deg, var(--brand), var(--brand-2))",
              }}
            />
            <img
              src="/assets/mark.svg"
              alt=""
              width={48}
              height={48}
              className="relative h-12 w-12 rounded-2xl shadow-[var(--shadow-sm)]"
            />
          </div>
          <div>
            <div className="inline-flex items-center gap-1.5 text-lg font-extrabold tracking-tight text-[var(--ink)]">
              <span>Shione</span>
              <span className="inline-flex items-center gap-0.5 rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)] px-1.5 py-px font-mono text-[10px] font-semibold text-[var(--brand-ink)]">
                <StarGlint className="h-2.5 w-2.5" />
                汐音
              </span>
            </div>
            <div className="mt-0.5 text-xs text-[var(--muted)]">
              {t("汐音工作台")}
            </div>
          </div>
        </a>

        {/* Crystalline Anime-Tech Split Stage */}
        <div className="card-surface overflow-hidden rounded-3xl shadow-[var(--shadow-lg)] lg:grid lg:grid-cols-12">
          {/* Desktop Left Showcase Panel */}
          <div className="anime-grid-bg hud-frame relative hidden flex-col justify-between overflow-hidden border-r border-[var(--line)] bg-[var(--surface-2)]/45 p-8 lg:col-span-6 lg:flex">
            <div
              aria-hidden="true"
              className="prism-ribbon absolute inset-x-0 top-0"
            />
            <div className="relative z-10">
              <a href="/" className="inline-flex items-center gap-3">
                <img
                  src="/assets/mark.svg"
                  alt=""
                  width={42}
                  height={42}
                  className="h-10.5 w-10.5 rounded-2xl shadow-[var(--shadow-sm)]"
                />
                <div>
                  <div className="flex items-center gap-2">
                    <span className="text-lg font-extrabold tracking-tight text-[var(--ink)]">
                      Shione
                    </span>
                    <span className="inline-flex items-center gap-1 rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)] px-2 py-0.5 font-mono text-[10px] font-bold tracking-wider text-[var(--brand-ink)]">
                      <StarGlint className="h-2.5 w-2.5" />
                      汐音
                    </span>
                  </div>
                </div>
              </a>
            </div>

            {/* Bespoke Offline Anime Prism Artwork */}
            <div className="relative z-10 my-4 flex items-center justify-center">
              <ShioneHeroArt className="h-auto w-full max-w-[380px]" />
            </div>
          </div>
          <div className="relative flex flex-col justify-center p-6 sm:p-8 lg:col-span-6 lg:p-10">
            <div
              aria-hidden="true"
              className="prism-ribbon absolute inset-x-0 top-0 lg:hidden"
            />
            <div className="text-center lg:text-left">
              <h1 className="text-2xl font-extrabold tracking-tight text-[var(--ink)]">
                {t("登录汐音")}
              </h1>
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
                  required
                  aria-invalid={Boolean(error)}
                  aria-describedby={error ? "login-error" : undefined}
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
                    aria-describedby={error ? "login-error" : undefined}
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
                  id="login-error" role="alert"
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
    </div>
  );
}
