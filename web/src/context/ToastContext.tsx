import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";
import { AlertTriangle, CheckCircle2, Info, X, XCircle } from "lucide-react";
import { t } from "@/i18n";
import { haptic } from "@/lib/telegram";

export type ToastTone = "ok" | "info" | "warn" | "error";

interface ToastItem {
  id: number;
  message: string;
  tone: ToastTone;
}

export interface ConfirmOptions {
  title: string;
  message?: string;
  confirmText?: string;
  cancelText?: string;
  danger?: boolean;
}

interface ToastContextValue {
  toast: (message: string, tone?: ToastTone | boolean) => void;
  confirm: (opts: ConfirmOptions) => Promise<boolean>;
}

const ToastContext = createContext<ToastContextValue | null>(null);

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) throw new Error("useToast must be used within ToastProvider");
  return ctx;
}

const DURATIONS: Record<ToastTone, number> = {
  ok: 4000,
  info: 5500,
  warn: 7000,
  error: 9000,
};

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const seqRef = useRef(0);
  const timersRef = useRef<Map<number, number>>(new Map());

  const [confirmState, setConfirmState] = useState<{
    opts: ConfirmOptions;
    resolve: (ok: boolean) => void;
  } | null>(null);

  const dismiss = useCallback((id: number) => {
    const timer = timersRef.current.get(id);
    if (timer) {
      window.clearTimeout(timer);
      timersRef.current.delete(id);
    }
    setToasts((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const toast = useCallback(
    (message: string, toneArg: ToastTone | boolean = "ok") => {
      const tone: ToastTone =
        toneArg === true
          ? "error"
          : toneArg === false
            ? "ok"
            : toneArg;
      const id = ++seqRef.current;
      haptic(
        tone === "error"
          ? "error"
          : tone === "warn"
            ? "warning"
            : tone === "info"
              ? "light"
              : "success"
      );
      setToasts((prev) => {
        const next = [...prev, { id, message, tone }];
        return next.length > 3 ? next.slice(next.length - 3) : next;
      });
      const timer = window.setTimeout(() => dismiss(id), DURATIONS[tone]);
      timersRef.current.set(id, timer);
    },
    [dismiss]
  );

  const confirm = useCallback((opts: ConfirmOptions): Promise<boolean> => {
    return new Promise((resolve) => {
      setConfirmState({ opts, resolve });
    });
  }, []);

  const settleConfirm = useCallback(
    (ok: boolean) => {
      setConfirmState((cur) => {
        if (cur) cur.resolve(ok);
        return null;
      });
    },
    []
  );

  useEffect(() => {
    if (!confirmState) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        settleConfirm(false);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [confirmState, settleConfirm]);

  const toneIcon = (tone: ToastTone) => {
    if (tone === "error")
      return <XCircle className="h-4 w-4 shrink-0 text-[var(--bad)]" />;
    if (tone === "warn")
      return <AlertTriangle className="h-4 w-4 shrink-0 text-[var(--warn)]" />;
    if (tone === "info")
      return <Info className="h-4 w-4 shrink-0 text-[var(--info)]" />;
    return <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--ok)]" />;
  };

  return (
    <ToastContext.Provider value={{ toast, confirm }}>
      {children}

      {/* Toast Stack */}
      {toasts.length > 0 && (
        <div
          id="notice"
          aria-live="polite"
          className="toast-stack fixed bottom-20 right-4 z-[80] flex max-w-sm flex-col gap-2 sm:bottom-5"
        >
          {toasts.map((item) => {
            const barTone =
              item.tone === "error"
                ? "bg-[var(--bad)]"
                : item.tone === "warn"
                  ? "bg-[var(--warn)]"
                  : item.tone === "info"
                    ? "bg-[var(--brand)]"
                    : "bg-[var(--ok)]";
            return (
              <div
                key={item.id}
                role={item.tone === "error" ? "alert" : "status"}
                className="panel-elevated modal-enter relative flex items-start gap-2.5 overflow-hidden rounded-2xl px-4 py-3 pl-4.5 text-sm text-[var(--ink)]"
              >
                <span
                  aria-hidden="true"
                  className={`absolute inset-y-0 left-0 w-1 ${barTone}`}
                />
                <span className="mt-0.5">{toneIcon(item.tone)}</span>
                <span className="flex-1 leading-snug font-medium">
                  {item.message}
                </span>
                <button
                  type="button"
                  aria-label={t("关闭提示")}
                  onClick={() => dismiss(item.id)}
                  className="rounded-full p-0.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            );
          })}
        </div>
      )}

      {/* Confirm Dialog */}
      {confirmState && (
        <div
          className="backdrop-enter fixed inset-0 z-[90] flex items-center justify-center bg-slate-950/50 p-4 backdrop-blur-sm"
          onClick={() => settleConfirm(false)}
        >
          <div
            role="alertdialog"
            aria-modal="true"
            className="panel-elevated modal-enter w-full max-w-md overflow-hidden rounded-2xl"
            onClick={(e) => e.stopPropagation()}
          >
            <div
              aria-hidden="true"
              className={
                confirmState.opts.danger
                  ? "h-[2.5px] w-full bg-[var(--bad)]"
                  : "bg-[var(--brand)]"
              }
            />
            <div className="p-5 sm:p-6">
              <div className="flex items-start gap-3">
                <div
                  className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border ${
                    confirmState.opts.danger
                      ? "border-[var(--bad-line)] bg-[var(--bad-soft)] text-[var(--bad)]"
                      : "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                  }`}
                >
                  {confirmState.opts.danger ? (
                    <AlertTriangle className="h-5 w-5" />
                  ) : (
                    <Info className="h-5 w-5" />
                  )}
                </div>
                <div className="min-w-0 flex-1">
                  <h2 className="text-base font-bold text-[var(--ink)]">
                    {confirmState.opts.title}
                  </h2>
                  {confirmState.opts.message && (
                    <p className="mt-1.5 text-sm leading-relaxed text-[var(--muted)]">
                      {confirmState.opts.message}
                    </p>
                  )}
                </div>
              </div>
              <div className="mt-5 flex justify-end gap-2.5">
                <button
                  type="button"
                  onClick={() => settleConfirm(false)}
                  className="btn-secondary rounded-xl px-4 py-2 text-sm font-medium"
                >
                  {confirmState.opts.cancelText || t("取消")}
                </button>
                <button
                  type="button"
                  autoFocus={!confirmState.opts.danger}
                  onClick={() => settleConfirm(true)}
                  className={`${
                    confirmState.opts.danger ? "btn-danger" : "btn-primary"
                  } rounded-xl px-4 py-2 text-sm font-semibold`}
                >
                  {confirmState.opts.confirmText || t("确认")}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </ToastContext.Provider>
  );
}
