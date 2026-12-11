import React from "react";
import { AlertTriangle, Home, RotateCcw } from "lucide-react";
import { t } from "@/i18n";

interface ErrorBoundaryProps {
  /** Any change (e.g. the current route) clears a caught error. */
  resetKey: string;
  /** Called by "返回首页" after the error is cleared. */
  onHome: () => void;
  children: React.ReactNode;
}

interface ErrorBoundaryState {
  failed: boolean;
}

/**
 * ErrorBoundary keeps a render error in one page from blanking the whole
 * app. It shows a short notice with retry and home actions and never shows
 * the stack trace.
 */
export class ErrorBoundary extends React.Component<
  ErrorBoundaryProps,
  ErrorBoundaryState
> {
  state: ErrorBoundaryState = { failed: false };

  static getDerivedStateFromError(): ErrorBoundaryState {
    return { failed: true };
  }

  componentDidCatch(error: unknown) {
    // Keep the details in the console for debugging only.
    console.error("page render failed", error);
  }

  componentDidUpdate(prev: ErrorBoundaryProps) {
    if (this.state.failed && prev.resetKey !== this.props.resetKey) {
      this.setState({ failed: false });
    }
  }

  private retry = () => {
    this.setState({ failed: false });
  };

  private home = () => {
    this.setState({ failed: false });
    this.props.onHome();
  };

  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <div
        role="alert"
        className="card-surface mx-auto my-8 flex max-w-md flex-col items-center justify-center rounded-2xl px-6 py-12 text-center"
      >
        <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-2xl border border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]">
          <AlertTriangle className="h-5 w-5" />
        </div>
        <h2 className="text-base font-semibold tracking-tight text-[var(--ink)]">
          {t("页面出错了")}
        </h2>
        <p className="mt-1.5 max-w-sm text-[13px] leading-relaxed text-[var(--muted)]">
          {t("这个页面暂时无法显示，请重试或返回首页。")}
        </p>
        <div className="mt-5 flex flex-wrap justify-center gap-2.5">
          <button
            type="button"
            onClick={this.retry}
            className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
          >
            <RotateCcw className="h-3.5 w-3.5" />
            {t("重试")}
          </button>
          <button
            type="button"
            onClick={this.home}
            className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
          >
            <Home className="h-3.5 w-3.5" />
            {t("返回首页")}
          </button>
        </div>
      </div>
    );
  }
}
