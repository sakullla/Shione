declare global {
  interface Window {
    Telegram?: {
      WebApp?: TelegramWebApp;
    };
    __applyTelegramTheme?: (useNative: boolean) => {
      bg?: string;
      header?: string;
      bottom?: string;
      button?: string;
      buttonText?: string;
    } | null;
  }
}

export interface TelegramWebApp {
  initData?: string;
  colorScheme?: "light" | "dark";
  themeParams?: Record<string, string>;
  ready?: () => void;
  expand?: () => void;
  close?: () => void;
  disableVerticalSwipes?: () => void;
  isVersionAtLeast?: (ver: string) => boolean;
  setHeaderColor?: (color: string) => void;
  setBackgroundColor?: (color: string) => void;
  setBottomBarColor?: (color: string) => void;
  onEvent?: (event: string, cb: () => void) => void;
  offEvent?: (event: string, cb: () => void) => void;
  HapticFeedback?: {
    impactOccurred: (style: "light" | "medium" | "heavy") => void;
    notificationOccurred: (type: "success" | "warning" | "error") => void;
  };
  BackButton?: {
    show: () => void;
    hide: () => void;
    onClick: (cb: () => void) => void;
    offClick?: (cb: () => void) => void;
  };
  MainButton?: {
    setText: (text: string) => void;
    setParams?: (params: { color?: string; text_color?: string }) => void;
    show: () => void;
    hide: () => void;
    enable: () => void;
    disable: () => void;
    showProgress?: (leaveActive?: boolean) => void;
    hideProgress?: () => void;
    onClick: (cb: () => void) => void;
    offClick?: (cb: () => void) => void;
  };
}

export function isMiniApp(): boolean {
  return (
    typeof document !== "undefined" &&
    document.documentElement.dataset.mini === "true"
  );
}

export function getTelegramBridge(): TelegramWebApp | null {
  if (!isMiniApp()) return null;
  return window.Telegram?.WebApp || null;
}

export function haptic(kind: "light" | "success" | "warning" | "error"): void {
  try {
    const tg = getTelegramBridge();
    if (!tg?.HapticFeedback) return;
    if (kind === "light") tg.HapticFeedback.impactOccurred("light");
    else tg.HapticFeedback.notificationOccurred(kind);
  } catch {
    // ignore
  }
}

export function paintThemeSurface(theme: "light" | "dark"): void {
  const root = document.documentElement;
  root.dataset.theme = theme;
  root.classList.toggle("dark", theme === "dark");
  let saved: string | null = null;
  try {
    saved = localStorage.getItem("tide-theme");
  } catch {
    // ignore
  }
  const mini = isMiniApp();
  const native =
    mini && !saved && typeof window.__applyTelegramTheme === "function"
      ? window.__applyTelegramTheme(true)
      : (typeof window.__applyTelegramTheme === "function" &&
          window.__applyTelegramTheme(false),
        null);
  const dark = theme === "dark";
  const bg = native?.bg || (dark ? "#070c16" : "#f6f8fa");
  const header = native?.header || (dark ? "#0e1624" : "#ffffff");
  const bottom = native?.bottom || header;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute("content", bg);
  try {
    const bridge = getTelegramBridge();
    if (bridge?.isVersionAtLeast?.("6.1")) {
      bridge.setHeaderColor?.(header);
      bridge.setBackgroundColor?.(bg);
      bridge.MainButton?.setParams?.({
        color: native?.button || (dark ? "#38bdf8" : "#0a7b9a"),
        text_color: native?.buttonText || (dark ? "#070c16" : "#ffffff"),
      });
    }
    if (bridge?.isVersionAtLeast?.("7.10")) {
      bridge.setBottomBarColor?.(bottom);
    }
  } catch {
    // ignore
  }
}
