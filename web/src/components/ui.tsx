import React, {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import {
  AlertCircle,
  AlertTriangle,
  ArrowLeft,
  Check,
  CheckCircle2,
  ChevronDown,
  Info,
  Search,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { formatBytes, GiB, MiB, type Tone } from "@/lib/format";
import type { GroupLimits } from "@/types/api";

const BADGE_CLASSES: Record<Tone | "brand", string> = {
  ok: "bg-[var(--ok-soft)] text-[var(--ok)]",
  warn: "bg-[var(--warn-soft)] text-[var(--warn)]",
  bad: "bg-[var(--bad-soft)] text-[var(--bad)]",
  info: "bg-[var(--info-soft)] text-[var(--info)]",
  brand: "bg-[var(--brand-soft)] text-[var(--brand-ink)]",
  neutral: "bg-[var(--surface-2)] text-[var(--ink-2)]",
};

const BADGE_OUTLINE_CLASSES: Record<Tone | "brand", string> = {
  ok: "border border-[var(--ok-line)] bg-[var(--ok-soft)] text-[var(--ok)]",
  warn: "border border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]",
  bad: "border border-[var(--bad-line)] bg-[var(--bad-soft)] text-[var(--bad)]",
  info: "border border-[var(--info-line)] bg-[var(--info-soft)] text-[var(--info)]",
  brand: "border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]",
  neutral: "border border-[var(--line)] bg-transparent text-[var(--ink-2)]",
};

const TONE_DOT_CLASSES: Record<Tone | "brand", string> = {
  ok: "bg-[var(--ok)] text-[var(--ok)]",
  warn: "bg-[var(--warn)] text-[var(--warn)]",
  bad: "bg-[var(--bad)] text-[var(--bad)]",
  info: "bg-[var(--info)] text-[var(--info)]",
  brand: "bg-[var(--brand)] text-[var(--brand)]",
  neutral: "bg-[var(--muted)] text-[var(--muted)]",
};

export function Badge({
  children,
  tone = "neutral",
  dot = false,
  pulse = false,
  variant = "subtle",
  className = "",
}: {
  children: React.ReactNode;
  tone?: Tone | "brand";
  dot?: boolean;
  pulse?: boolean;
  variant?: "subtle" | "outline" | "dot";
  className?: string;
}) {
  const showDot = dot || variant === "dot";
  const toneClass =
    variant === "dot"
      ? "bg-transparent px-0 text-[var(--ink-2)]"
      : variant === "outline"
        ? `px-2 py-0.5 ${BADGE_OUTLINE_CLASSES[tone]}`
        : `px-2 py-0.5 ${BADGE_CLASSES[tone]}`;

  return (
    <span
      className={`inline-flex max-w-full shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md text-xs font-medium leading-tight ${toneClass} ${className}`}
    >
      {showDot && (
        <span
          aria-hidden="true"
          className={`h-1.5 w-1.5 shrink-0 rounded-full ${TONE_DOT_CLASSES[tone]} ${
            pulse ? "status-pulse" : ""
          }`}
        />
      )}
      {children}
    </span>
  );
}

export function Card({
  title,
  subtitle,
  actions,
  children,
  className = "",
  noPadding = false,
}: {
  title?: React.ReactNode;
  subtitle?: React.ReactNode;
  actions?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
  noPadding?: boolean;
}) {
  return (
    <section
      className={`card-surface rounded-xl ${noPadding ? "" : "p-4 sm:p-5"} ${className}`}
    >
      {(title || actions) && (
        <div
          className={`flex flex-wrap items-start justify-between gap-3 ${
            noPadding
              ? "border-b border-[var(--line)] px-4 py-3.5 sm:px-5"
              : "mb-3.5"
          }`}
        >
          <div className="min-w-0 max-w-full">
            {title && (
              <h2 className="break-words text-sm font-semibold tracking-tight text-[var(--ink)] sm:text-[15px]">
                {title}
              </h2>
            )}
            {subtitle && (
              <p className="mt-0.5 break-words text-xs leading-relaxed text-[var(--muted)]">
                {subtitle}
              </p>
            )}
          </div>
          {actions && (
            <div className="flex max-w-full flex-wrap items-center gap-2">
              {actions}
            </div>
          )}
        </div>
      )}
      {children}
    </section>
  );
}

export function PageHeader({
  title,
  subtitle,
  backHref,
  backLabel,
  actions,
}: {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  backHref?: string;
  backLabel?: string;
  actions?: React.ReactNode;
}) {
  return (
    <div className="mb-4 flex flex-wrap items-start justify-between gap-3 sm:mb-5">
      <div className="min-w-0 max-w-full">
        {backHref && backLabel && (
          <a
            href={backHref}
            className="mb-1 inline-flex items-center gap-1 text-xs font-medium text-[var(--muted)] transition-colors hover:text-[var(--ink)]"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            {backLabel}
          </a>
        )}
        <h1 className="break-words text-lg font-semibold tracking-tight text-[var(--ink)] sm:text-xl">
          {title}
        </h1>
        {subtitle && (
          <p className="mt-0.5 break-words text-xs leading-relaxed text-[var(--muted)] sm:text-[13px]">
            {subtitle}
          </p>
        )}
      </div>
      {actions && (
        <div className="flex max-w-full flex-wrap items-center gap-2">
          {actions}
        </div>
      )}
    </div>
  );
}

export function AlertBanner({
  tone = "info",
  title,
  children,
  actions,
  className = "",
}: {
  tone?: "ok" | "warn" | "bad" | "info";
  title?: React.ReactNode;
  children?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  const styles: Record<string, string> = {
    ok: "bg-[var(--ok-soft)] border-[var(--ok-line)] text-[var(--ink)]",
    warn: "bg-[var(--warn-soft)] border-[var(--warn-line)] text-[var(--ink)]",
    bad: "bg-[var(--bad-soft)] border-[var(--bad-line)] text-[var(--ink)]",
    info: "bg-[var(--info-soft)] border-[var(--info-line)] text-[var(--ink)]",
  };
  const icon =
    tone === "ok" ? (
      <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--ok)]" />
    ) : tone === "warn" ? (
      <AlertTriangle className="h-4 w-4 shrink-0 text-[var(--warn)]" />
    ) : tone === "bad" ? (
      <AlertCircle className="h-4 w-4 shrink-0 text-[var(--bad)]" />
    ) : (
      <Info className="h-4 w-4 shrink-0 text-[var(--info)]" />
    );

  return (
    <div
      role={tone === "bad" ? "alert" : "status"}
      className={`flex flex-col gap-2.5 rounded-xl border px-3.5 py-3 text-sm sm:flex-row sm:items-start sm:justify-between ${styles[tone]} ${className}`}
    >
      <div className="flex min-w-0 flex-1 items-start gap-2.5">
        <span className="mt-0.5 shrink-0">{icon}</span>
        <div className="min-w-0 flex-1 space-y-0.5">
          {title && (
            <div className="break-words text-sm font-semibold">{title}</div>
          )}
          {children && (
            <div className="break-words text-xs leading-relaxed text-[var(--ink-2)]">
              {children}
            </div>
          )}
        </div>
      </div>
      {actions && (
        <div className="flex flex-wrap items-center gap-2 sm:shrink-0">
          {actions}
        </div>
      )}
    </div>
  );
}

export function Toggle({
  checked,
  onChange,
  label,
  description,
  disabled = false,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  label?: string;
  description?: string;
  disabled?: boolean;
}) {
  return (
    <label
      className={`inline-flex cursor-pointer items-start gap-3 select-none ${
        disabled ? "cursor-not-allowed opacity-50" : ""
      }`}
    >
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => !disabled && onChange(!checked)}
        className={`relative mt-0.5 inline-flex h-5.5 w-10 shrink-0 items-center rounded-full border transition-all duration-200 ${
          checked
            ? "border-transparent bg-[var(--brand)]"
            : "border-[var(--line)] bg-[var(--surface-3)]"
        }`}
      >
        <span
          className={`inline-block h-4 w-4 rounded-full bg-white shadow-sm transition-transform duration-200 ${
            checked ? "translate-x-5" : "translate-x-0.5"
          }`}
        />
      </button>
      {(label || description) && (
        <span className="min-w-0">
          {label && (
            <span className="block text-sm font-medium text-[var(--ink)]">
              {label}
            </span>
          )}
          {description && (
            <span className="mt-0.5 block text-xs leading-relaxed text-[var(--muted)]">
              {description}
            </span>
          )}
        </span>
      )}
    </label>
  );
}

let bodyScrollLockCount = 0;
let bodyScrollPrevOverflow = "";

export function acquireBodyScrollLock(): () => void {
  if (typeof document === "undefined") return () => {};
  if (bodyScrollLockCount === 0) {
    bodyScrollPrevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
  }
  bodyScrollLockCount += 1;
  let released = false;
  return () => {
    if (released) return;
    released = true;
    bodyScrollLockCount = Math.max(0, bodyScrollLockCount - 1);
    if (bodyScrollLockCount === 0) {
      document.body.style.overflow = bodyScrollPrevOverflow;
    }
  };
}

interface OverlayEscapeEntry {
  id: number;
  onCloseRef: React.MutableRefObject<() => void>;
}

const overlayEscapeStack: OverlayEscapeEntry[] = [];
let nextOverlayEscapeId = 1;
let overlayEscapeListenerBound = false;

function onGlobalOverlayEscape(e: KeyboardEvent) {
  if (e.defaultPrevented || e.key !== "Escape") return;
  const top = overlayEscapeStack[overlayEscapeStack.length - 1];
  if (!top) return;
  e.preventDefault();
  e.stopPropagation();
  top.onCloseRef.current();
}

export function useOverlayLayer({
  open,
  onClose,
  containerRef,
  skipRestoreFocusRef,
  restoreFocusRef,
  autoFocusContainer = false,
  lockScroll = true,
}: {
  open: boolean;
  onClose: () => void;
  containerRef?: React.RefObject<HTMLElement | null>;
  skipRestoreFocusRef?: React.MutableRefObject<boolean>;
  restoreFocusRef?: React.RefObject<HTMLElement | null>;
  autoFocusContainer?: boolean;
  lockScroll?: boolean;
}): void {
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useEffect(() => {
    if (!open || typeof document === "undefined") return;

    const previouslyFocused =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;

    const releaseScrollLock = lockScroll ? acquireBodyScrollLock() : () => {};

    const entryId = nextOverlayEscapeId++;
    overlayEscapeStack.push({ id: entryId, onCloseRef });
    if (!overlayEscapeListenerBound) {
      window.addEventListener("keydown", onGlobalOverlayEscape);
      overlayEscapeListenerBound = true;
    }

    // The uppermost dialog owns keyboard navigation until it closes.
    const trapTab = (event: KeyboardEvent) => {
      if (event.key !== "Tab" || event.defaultPrevented ||
          overlayEscapeStack.at(-1)?.id !== entryId) return;
      const panel = containerRef?.current;
      if (!panel) return;
      const targets = Array.from(panel.querySelectorAll<HTMLElement>(
        'button, a[href], input, select, textarea, [tabindex]'
      )).filter(el => el.tabIndex >= 0 && !el.matches(":disabled, [inert] *") &&
        el.getClientRects().length && getComputedStyle(el).visibility !== "hidden");
      const active = document.activeElement;
      const outside = !active || active === panel || !panel.contains(active);
      if (!targets.length || outside ||
          (event.shiftKey ? active === targets[0] : active === targets.at(-1))) {
        event.preventDefault();
        ((event.shiftKey ? targets.at(-1) : targets[0]) || panel).focus();
      }
    };
    window.addEventListener("keydown", trapTab);
    let focusRaf = 0;
    if (autoFocusContainer) {
      focusRaf = window.requestAnimationFrame(() => {
        const container = containerRef?.current;
        if (!container) return;
        const active = document.activeElement;
        if (!active || !container.contains(active)) {
          container.focus({ preventScroll: true });
        }
      });
    }

    return () => {
      window.removeEventListener("keydown", trapTab);
      if (focusRaf) window.cancelAnimationFrame(focusRaf);
      const idx = overlayEscapeStack.findIndex((e) => e.id === entryId);
      if (idx >= 0) overlayEscapeStack.splice(idx, 1);
      if (overlayEscapeStack.length === 0 && overlayEscapeListenerBound) {
        window.removeEventListener("keydown", onGlobalOverlayEscape);
        overlayEscapeListenerBound = false;
      }
      releaseScrollLock();

      if (!skipRestoreFocusRef?.current) {
        const focusTarget =
          previouslyFocused &&
          previouslyFocused.isConnected &&
          previouslyFocused !== document.body
            ? previouslyFocused
            : restoreFocusRef?.current && restoreFocusRef.current.isConnected
              ? restoreFocusRef.current
              : null;
        focusTarget?.focus({ preventScroll: true });
      }
    };
  }, [open, autoFocusContainer, lockScroll, containerRef, skipRestoreFocusRef, restoreFocusRef]);
}

export function Modal({
  open,
  onClose,
  title,
  subtitle,
  children,
  footer,
  size = "lg",
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  subtitle?: string;
  children: React.ReactNode;
  footer?: React.ReactNode;
  size?: "sm" | "md" | "lg" | "xl";
}) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  useOverlayLayer({
    open,
    onClose,
    containerRef: dialogRef,
    autoFocusContainer: true,
  });

  if (!open || typeof document === "undefined") return null;

  const widthClass = {
    sm: "max-w-md",
    md: "max-w-xl",
    lg: "max-w-2xl",
    xl: "max-w-4xl",
  }[size];

  return createPortal(
    <div
      className="overlay-backdrop backdrop-enter fixed inset-0 z-[70] flex items-center justify-center p-3 backdrop-blur-sm sm:p-5"
      onClick={onClose}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        className={`panel-elevated modal-enter flex max-h-[90dvh] w-full flex-col overflow-hidden rounded-xl focus:outline-none ${widthClass}`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex shrink-0 items-start justify-between gap-3 border-b border-[var(--line)] px-5 py-4 sm:px-6">
          <div className="min-w-0">
            <h2 className="break-words text-base font-semibold tracking-tight text-[var(--ink)]">
              {title}
            </h2>
            {subtitle && (
              <p className="mt-0.5 break-words text-xs leading-relaxed text-[var(--muted)]">
                {subtitle}
              </p>
            )}
          </div>
          <button
            type="button"
            aria-label={t("关闭窗口")}
            onClick={onClose}
            className="shrink-0 rounded-lg p-1.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="flex-1 overflow-y-auto px-5 py-4 sm:px-6 sm:py-5">
          {children}
        </div>

        {footer && (
          <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-[var(--line)] bg-[var(--surface-2)]/50 px-5 py-3.5 sm:px-6">
            {footer}
          </div>
        )}
      </div>
    </div>,
    document.body
  );
}

export interface DrawerProps {
  open: boolean;
  onClose: () => void;
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  headerActions?: React.ReactNode;
  children: React.ReactNode;
  footer?: React.ReactNode;
  size?: "md" | "lg" | "xl";
  side?: "right" | "left";
  ariaLabel?: string;
  className?: string;
}

export function Drawer({
  open,
  onClose,
  title,
  subtitle,
  headerActions,
  children,
  footer,
  size = "lg",
  side = "right",
  ariaLabel,
  className = "",
}: DrawerProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null);
  useOverlayLayer({
    open,
    onClose,
    containerRef: dialogRef,
    autoFocusContainer: true,
  });

  if (!open || typeof document === "undefined") return null;

  const widthClass = {
    md: "max-w-md",
    lg: "max-w-xl",
    xl: "max-w-2xl",
  }[size];

  const resolvedAriaLabel =
    ariaLabel || (typeof title === "string" ? title : t("详情抽屉"));

  return createPortal(
    <div
      className={`overlay-backdrop backdrop-enter fixed inset-0 z-[72] flex backdrop-blur-[3px] ${
        side === "left" ? "justify-start" : "justify-end"
      }`}
      onClick={onClose}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label={resolvedAriaLabel}
        tabIndex={-1}
        className={`panel-elevated flex h-full w-full flex-col overflow-hidden focus:outline-none ${
          side === "left"
            ? "drawer-enter-left border-r border-l-0 sm:rounded-r-xl"
            : "drawer-enter-right border-l border-r-0 sm:rounded-l-xl"
        } border-y-0 ${widthClass} ${className}`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex shrink-0 items-start justify-between gap-3 border-b border-[var(--line)] px-5 py-4 sm:px-6">
          <div className="min-w-0 flex-1">
            <div className="break-words text-base font-semibold tracking-tight text-[var(--ink)]">
              {title}
            </div>
            {subtitle && (
              <div className="mt-0.5 break-words text-xs leading-relaxed text-[var(--muted)]">
                {subtitle}
              </div>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {headerActions}
            <button
              type="button"
              aria-label={t("关闭窗口")}
              onClick={onClose}
              className="rounded-lg p-1.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        <div className="flex-1 overflow-y-auto px-5 py-4 sm:px-6 sm:py-5">
          {children}
        </div>

        {footer && (
          <div className="safe-bottom flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-[var(--line)] bg-[var(--surface-2)]/50 px-5 py-3.5 sm:px-6">
            {footer}
          </div>
        )}
      </div>
    </div>,
    document.body
  );
}

export interface DropdownMenuItem {
  id?: string;
  label: string;
  description?: string;
  icon?: React.ReactNode;
  shortcut?: string;
  tone?: "default" | "danger";
  disabled?: boolean;
  href?: string;
  download?: string;
  target?: string;
  rel?: string;
  onSelect?: () => void;
  dividerBefore?: boolean;
  active?: boolean;
}

export interface DropdownMenuProps {
  trigger: React.ReactNode | ((state: { open: boolean }) => React.ReactNode);
  items: DropdownMenuItem[];
  align?: "left" | "right";
  minWidth?: number;
  ariaLabel?: string;
  triggerClassName?: string;
  menuClassName?: string;
  disabled?: boolean;
}

interface FloatingMenuPosition {
  left: number;
  top?: number;
  bottom?: number;
  width: number;
  maxHeight: number;
  placement: "bottom" | "top";
}

export function DropdownMenu({
  trigger,
  items,
  align = "right",
  minWidth = 204,
  ariaLabel,
  triggerClassName = "",
  menuClassName = "",
  disabled = false,
}: DropdownMenuProps) {
  const menuId = useId();
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const itemRefs = useRef<Array<HTMLElement | null>>([]);
  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(-1);
  const [menuPos, setMenuPos] = useState<FloatingMenuPosition | null>(null);

  const findFirstEnabled = useCallback(
    () => items.findIndex((item) => !item.disabled),
    [items]
  );

  const findLastEnabled = useCallback(() => {
    for (let i = items.length - 1; i >= 0; i--) {
      if (!items[i].disabled) return i;
    }
    return -1;
  }, [items]);

  const findNextEnabled = useCallback(
    (start: number, step: 1 | -1) => {
      if (items.length === 0) return -1;
      for (let offset = 1; offset <= items.length; offset++) {
        const idx = (start + step * offset + items.length) % items.length;
        if (!items[idx].disabled) return idx;
      }
      return -1;
    },
    [items]
  );

  const updatePosition = useCallback(() => {
    const btn = triggerRef.current;
    if (!btn) return;
    const rect = btn.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    if (
      (rect.width === 0 && rect.height === 0) ||
      rect.bottom < 0 ||
      rect.top > vh
    ) {
      setOpen(false);
      return;
    }

    const gap = 6;
    const edgePad = 8;
    const desiredWidth = Math.max(rect.width, minWidth);
    const width = Math.min(desiredWidth, Math.max(160, vw - edgePad * 2));

    let left = align === "right" ? rect.right - width : rect.left;
    left = Math.max(edgePad, Math.min(left, vw - width - edgePad));

    const spaceBelow = Math.max(0, vh - rect.bottom - gap - edgePad);
    const spaceAbove = Math.max(0, rect.top - gap - edgePad);
    const measuredHeight = menuRef.current
      ? Math.min(menuRef.current.scrollHeight + 10, 340)
      : Math.min(Math.max(items.length, 1) * 38 + 16, 340);

    const flipTop =
      spaceBelow < Math.min(measuredHeight, 180) && spaceAbove > spaceBelow;

    if (flipTop) {
      setMenuPos({
        left,
        bottom: Math.max(edgePad, vh - rect.top + gap),
        width,
        maxHeight: Math.min(340, Math.max(120, spaceAbove)),
        placement: "top",
      });
    } else {
      setMenuPos({
        left,
        top: Math.max(edgePad, rect.bottom + gap),
        width,
        maxHeight: Math.min(340, Math.max(120, spaceBelow)),
        placement: "bottom",
      });
    }
  }, [align, items.length, minWidth]);

  useEffect(() => {
    if (disabled && open) setOpen(false);
  }, [disabled, open]);

  useLayoutEffect(() => {
    if (!open) {
      setMenuPos(null);
      return;
    }
    updatePosition();
    const raf = window.requestAnimationFrame(updatePosition);
    return () => window.cancelAnimationFrame(raf);
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) return;
    const onResize = () => updatePosition();
    const onScroll = (e: Event) => {
      const target = e.target as Node | null;
      if (target && menuRef.current?.contains(target)) return;
      updatePosition();
    };
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (triggerRef.current?.contains(target)) return;
      if (menuRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onWindowKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        e.stopImmediatePropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };

    window.addEventListener("resize", onResize);
    window.addEventListener("scroll", onScroll, true);
    document.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("keydown", onWindowKeyDown, true);
    return () => {
      window.removeEventListener("resize", onResize);
      window.removeEventListener("scroll", onScroll, true);
      document.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("keydown", onWindowKeyDown, true);
    };
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open || activeIndex < 0) return;
    itemRefs.current[activeIndex]?.scrollIntoView({ block: "nearest" });
  }, [open, activeIndex]);

  const executeItem = useCallback((item: DropdownMenuItem) => {
    if (item.disabled) return;
    setOpen(false);
    item.onSelect?.();
  }, []);

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (disabled) return;
    if (!open) {
      if (e.key === "ArrowDown" || e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        setActiveIndex(findFirstEnabled());
        setOpen(true);
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        setActiveIndex(findLastEnabled());
        setOpen(true);
      }
      return;
    }

    switch (e.key) {
      case "ArrowDown": {
        e.preventDefault();
        const next =
          activeIndex < 0
            ? findFirstEnabled()
            : findNextEnabled(activeIndex, 1);
        if (next >= 0) setActiveIndex(next);
        break;
      }
      case "ArrowUp": {
        e.preventDefault();
        const prev =
          activeIndex < 0
            ? findLastEnabled()
            : findNextEnabled(activeIndex, -1);
        if (prev >= 0) setActiveIndex(prev);
        break;
      }
      case "Home": {
        e.preventDefault();
        const first = findFirstEnabled();
        if (first >= 0) setActiveIndex(first);
        break;
      }
      case "End": {
        e.preventDefault();
        const last = findLastEnabled();
        if (last >= 0) setActiveIndex(last);
        break;
      }
      case "Enter":
      case " ": {
        e.preventDefault();
        const chosen = items[activeIndex];
        if (chosen && !chosen.disabled) {
          if (chosen.href) {
            itemRefs.current[activeIndex]?.click();
          } else {
            executeItem(chosen);
          }
        }
        break;
      }
      case "Tab": {
        setOpen(false);
        break;
      }
    }
  };

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        aria-label={ariaLabel}
        disabled={disabled}
        onClick={() => {
          if (disabled) return;
          if (open) {
            setOpen(false);
          } else {
            setActiveIndex(findFirstEnabled());
            setOpen(true);
          }
        }}
        onKeyDown={handleKeyDown}
        className={triggerClassName}
      >
        {typeof trigger === "function" ? trigger({ open }) : trigger}
      </button>

      {open &&
        menuPos &&
        typeof document !== "undefined" &&
        createPortal(
          <div
            ref={menuRef}
            id={menuId}
            role="menu"
            aria-label={ariaLabel}
            data-placement={menuPos.placement}
            tabIndex={-1}
            onKeyDown={handleKeyDown}
            onClick={(e) => e.stopPropagation()}
            style={{
              position: "fixed",
              left: `${menuPos.left}px`,
              top: menuPos.top !== undefined ? `${menuPos.top}px` : undefined,
              bottom:
                menuPos.bottom !== undefined ? `${menuPos.bottom}px` : undefined,
              width: `${menuPos.width}px`,
              maxHeight: `${menuPos.maxHeight}px`,
            }}
            className={`select-menu z-[95] overflow-y-auto ${menuClassName}`}
          >
            {items.map((item, idx) => {
              const isDanger = item.tone === "danger";
              const isActive = idx === activeIndex;
              const itemClasses = `flex min-h-[36px] w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-xs transition-colors sm:text-sm ${
                item.disabled
                  ? "cursor-not-allowed text-[var(--muted)] opacity-45"
                  : isDanger
                    ? isActive
                      ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                      : "text-[var(--bad)] hover:bg-[var(--bad-soft)]"
                    : isActive
                      ? "bg-[var(--surface-2)] text-[var(--ink)]"
                      : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
              }`;

              const content = (
                <>
                  {item.icon && (
                    <span
                      className={`flex shrink-0 items-center ${
                        isDanger ? "text-[var(--bad)]" : "text-[var(--muted)]"
                      }`}
                    >
                      {item.icon}
                    </span>
                  )}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-medium">
                      {item.label}
                    </span>
                    {item.description && (
                      <span className="block truncate text-[11px] font-normal text-[var(--muted)]">
                        {item.description}
                      </span>
                    )}
                  </span>
                  {item.shortcut && (
                    <kbd className="kbd-chip shrink-0">{item.shortcut}</kbd>
                  )}
                  {item.active && (
                    <Check className="h-3.5 w-3.5 shrink-0 text-[var(--brand-ink)]" />
                  )}
                </>
              );

              return (
                <React.Fragment key={item.id || `${item.label}-${idx}`}>
                  {item.dividerBefore && idx > 0 && (
                    <div
                      role="separator"
                      className="my-1 border-t border-[var(--line)]"
                    />
                  )}
                  {item.href && !item.disabled ? (
                    <a
                      ref={(el) => {
                        itemRefs.current[idx] = el;
                      }}
                      href={item.href}
                      download={item.download}
                      target={item.target}
                      rel={item.rel}
                      role="menuitem"
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={() => {
                        setOpen(false);
                        item.onSelect?.();
                      }}
                      className={itemClasses}
                    >
                      {content}
                    </a>
                  ) : (
                    <button
                      ref={(el) => {
                        itemRefs.current[idx] = el;
                      }}
                      type="button"
                      role="menuitem"
                      disabled={item.disabled}
                      onMouseEnter={() => {
                        if (!item.disabled) setActiveIndex(idx);
                      }}
                      onClick={() => executeItem(item)}
                      className={itemClasses}
                    >
                      {content}
                    </button>
                  )}
                </React.Fragment>
              );
            })}
          </div>,
          document.body
        )}
    </>
  );
}

export interface SegmentedOption<T extends string = string> {
  value: T;
  label: React.ReactNode;
  icon?: React.ReactNode;
  badge?: React.ReactNode;
  disabled?: boolean;
}

export interface SegmentedControlProps<T extends string = string> {
  value: T;
  onChange: (value: T) => void;
  options: SegmentedOption<T>[];
  ariaLabel?: string;
  size?: "sm" | "md";
  fullWidth?: boolean;
  className?: string;
}

export function SegmentedControl<T extends string = string>({
  value,
  onChange,
  options,
  ariaLabel,
  size = "md",
  fullWidth = false,
  className = "",
}: SegmentedControlProps<T>) {
  const tabRefs = useRef<Array<HTMLButtonElement | null>>([]);

  const handleKeyDown = (e: React.KeyboardEvent, idx: number) => {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    e.preventDefault();
    const step = e.key === "ArrowRight" ? 1 : -1;
    for (let offset = 1; offset <= options.length; offset++) {
      const nextIdx = (idx + step * offset + options.length) % options.length;
      const opt = options[nextIdx];
      if (!opt.disabled) {
        onChange(opt.value);
        tabRefs.current[nextIdx]?.focus();
        return;
      }
    }
  };

  const hasActiveEnabled = options.some(
    (opt) => opt.value === value && !opt.disabled
  );
  const firstEnabledIdx = options.findIndex((opt) => !opt.disabled);

  return (
    <div
      role="tablist"
      aria-label={ariaLabel}
      className={`${
        fullWidth ? "flex w-full" : "inline-flex w-max"
      } items-center gap-0.5 rounded-lg bg-[var(--surface-2)] p-0.5 ${className}`}
    >
      {options.map((opt, idx) => {
        const active = opt.value === value;
        const isTabStop =
          (active && !opt.disabled) ||
          (!hasActiveEnabled && idx === firstEnabledIdx);
        return (
          <button
            key={opt.value}
            ref={(el) => {
              tabRefs.current[idx] = el;
            }}
            type="button"
            role="tab"
            aria-selected={active}
            tabIndex={isTabStop ? 0 : -1}
            disabled={opt.disabled}
            onClick={() => !opt.disabled && onChange(opt.value)}
            onKeyDown={(e) => handleKeyDown(e, idx)}
            className={`inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-md font-medium transition-colors ${
              fullWidth ? "min-w-0 flex-1" : "shrink-0"
            } ${
              size === "sm"
                ? "px-2.5 py-1 text-xs"
                : "px-3 py-1.5 text-xs sm:text-sm"
            } ${
              opt.disabled
                ? "cursor-not-allowed text-[var(--muted)] opacity-45"
                : active
                  ? "bg-[var(--surface)] font-semibold text-[var(--ink)] shadow-[var(--shadow-xs)]"
                  : "text-[var(--muted)] hover:text-[var(--ink)]"
            }`}
          >
            {opt.icon && (
              <span
                className={`shrink-0 ${
                  active ? "text-[var(--brand-ink)]" : "text-[var(--muted)]"
                }`}
              >
                {opt.icon}
              </span>
            )}
            <span className={fullWidth ? "truncate" : ""}>{opt.label}</span>
            {opt.badge !== undefined && opt.badge !== null && (
              <span
                className={`shrink-0 rounded-md px-1.5 py-px text-[11px] tabular-nums ${
                  active
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "bg-[var(--surface-3)]/80 text-[var(--muted)]"
                }`}
              >
                {opt.badge}
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
}

export interface SearchInputProps
  extends Omit<
    React.InputHTMLAttributes<HTMLInputElement>,
    "value" | "onChange" | "size"
  > {
  value: string;
  onChange: (value: string) => void;
  onClear?: () => void;
  size?: "sm" | "md";
  shortcut?: string;
  containerClassName?: string;
}

export const SearchInput = React.forwardRef<HTMLInputElement, SearchInputProps>(
  function SearchInput(
    {
      value,
      onChange,
      onClear,
      size = "md",
      shortcut,
      containerClassName = "",
      className = "",
      onKeyDown,
      ...rest
    },
    ref
  ) {
    const innerRef = useRef<HTMLInputElement | null>(null);
    const setRefs = (el: HTMLInputElement | null) => {
      innerRef.current = el;
      if (typeof ref === "function") ref(el);
      else if (ref) ref.current = el;
    };

    const isInteractive = !rest.disabled && !rest.readOnly;

    const handleClear = () => {
      if (!isInteractive) return;
      onChange("");
      onClear?.();
      innerRef.current?.focus();
    };

    return (
      <div className={`relative flex items-center ${containerClassName}`}>
        <Search
          aria-hidden="true"
          className={`pointer-events-none absolute left-3 text-[var(--muted)] ${
            size === "sm" ? "h-3.5 w-3.5" : "h-4 w-4"
          }`}
        />
        <input
          ref={setRefs}
          type="text"
          value={value}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape" && value && isInteractive) {
              e.preventDefault();
              e.stopPropagation();
              handleClear();
            }
            onKeyDown?.(e);
          }}
          className={`field-input ${
            size === "sm"
              ? "py-1.5 pl-8.5 pr-8 text-xs"
              : "py-2 pl-9.5 pr-9 text-sm"
          } ${className}`}
          {...rest}
        />
        {value && isInteractive ? (
          <button
            type="button"
            aria-label={t("清空搜索")}
            onClick={handleClear}
            className="absolute right-2 rounded-md p-1 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        ) : (
          !value &&
          shortcut &&
          isInteractive && (
            <kbd className="kbd-chip pointer-events-none absolute right-2.5">
              {shortcut}
            </kbd>
          )
        )}
      </div>
    );
  }
);

export interface MetricStatProps {
  label: React.ReactNode;
  value: React.ReactNode;
  hint?: React.ReactNode;
  icon?: React.ReactNode;
  tone?: Tone | "brand";
  delta?: React.ReactNode;
  progress?: number;
  className?: string;
  compact?: boolean;
}

export function MetricStat({
  label,
  value,
  hint,
  icon,
  tone = "neutral",
  delta,
  progress,
  className = "",
  compact = false,
}: MetricStatProps) {
  const clampedProgress =
    typeof progress === "number" && Number.isFinite(progress)
      ? Math.max(0, Math.min(100, progress))
      : null;

  const valueColor =
    tone === "ok"
      ? "text-[var(--ok)]"
      : tone === "warn"
        ? "text-[var(--warn)]"
        : tone === "bad"
          ? "text-[var(--bad)]"
          : tone === "brand" || tone === "info"
            ? "text-[var(--brand-ink)]"
            : "text-[var(--ink)]";

  const progressStyle =
    tone === "brand" || tone === "info"
      ? {
          width: `${clampedProgress}%`,
          background: "var(--brand)",
        }
      : { width: `${clampedProgress}%` };

  return (
    <div
      className={`rounded-xl border border-[var(--line)] bg-[var(--surface)] ${
        compact ? "px-3.5 py-2.5" : "px-4 py-3.5"
      } ${className}`}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-1.5 text-xs font-medium text-[var(--muted)]">
          {icon ? (
            <span className="shrink-0 text-[var(--muted)]" aria-hidden="true">
              {icon}
            </span>
          ) : tone !== "neutral" ? (
            <span
              aria-hidden="true"
              className={`h-1.5 w-1.5 shrink-0 rounded-full ${TONE_DOT_CLASSES[tone]}`}
            />
          ) : null}
          <span className="truncate">{label}</span>
        </span>
        {delta && (
          <div className="shrink-0 text-xs font-medium tabular-nums text-[var(--muted)]">
            {delta}
          </div>
        )}
      </div>

      <div
        className={`mt-1.5 min-w-0 truncate font-semibold tracking-tight tabular-nums leading-tight ${
          compact ? "text-lg" : "text-xl sm:text-2xl"
        } ${valueColor}`}
      >
        {value}
      </div>

      {clampedProgress !== null && (
        <div className="mt-2 h-1 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
          <div
            className={`h-full rounded-full transition-[width] duration-300 ${
              tone === "brand" || tone === "info" ? "" : TONE_DOT_CLASSES[tone]
            }`}
            style={progressStyle}
          />
        </div>
      )}

      {hint && (
        <div className="mt-1 truncate text-xs text-[var(--muted)]">
          {hint}
        </div>
      )}
    </div>
  );
}

export function FloatingActionBar({
  open,
  children,
  className = "",
}: {
  open: boolean;
  children: React.ReactNode;
  className?: string;
}) {
  if (!open) return null;
  return (
    <div
      role="region"
      aria-label={t("批量操作栏")}
      className={`floating-action-bar fixed inset-x-3 bottom-[calc(4.25rem+max(env(safe-area-inset-bottom,0px),var(--tg-safe-area-inset-bottom,0px)))] z-40 mx-auto flex w-auto max-w-3xl flex-wrap items-center justify-between gap-2.5 rounded-xl px-4 py-2.5 sm:inset-x-6 md:bottom-5 ${className}`}
    >
      {children}
    </div>
  );
}

export function EmptyState({
  icon,
  title,
  description,
  action,
}: {
  icon?: React.ReactNode;
  title: string;
  description?: string;
  action?: React.ReactNode;
}) {
  return (
    <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--line)] bg-[var(--surface)]/50 px-6 py-10 text-center">
      {icon && (
        <div className="mb-3 flex h-10 w-10 items-center justify-center rounded-lg bg-[var(--surface-2)] text-[var(--muted)]">
          {icon}
        </div>
      )}
      <h3 className="text-sm font-semibold tracking-tight text-[var(--ink)]">
        {title}
      </h3>
      {description && (
        <p className="mt-1 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
          {description}
        </p>
      )}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

export function Skeleton({ kind = "list" }: { kind?: "list" | "report" | "form" }) {
  return (
    <div className="space-y-4" aria-hidden="true">
      <div className="skeleton-box h-7 w-48 rounded-lg" />
      {kind === "report" && (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          {[0, 1, 2, 3].map((i) => (
            <div key={i} className="skeleton-box h-20 rounded-xl" />
          ))}
        </div>
      )}
      <div className="skeleton-box h-52 rounded-xl" />
      <div className="skeleton-box h-28 rounded-xl" />
    </div>
  );
}

export interface SelectOption<T extends string | number = string> {
  value: T;
  label: string;
  description?: string;
  icon?: React.ReactNode;
  badge?: React.ReactNode;
  disabled?: boolean;
}

export interface SelectProps<T extends string | number = string> {
  value: T;
  onChange: (value: T) => void;
  options: SelectOption<T>[];
  id?: string;
  ariaLabel?: string;
  ariaLabelledBy?: string;
  placeholder?: string;
  disabled?: boolean;
  className?: string;
  menuClassName?: string;
  align?: "left" | "right";
  minMenuWidth?: number;
  emptyText?: string;
  /** Show inline search filter in menu ("auto" enables when options.length > 10). */
  searchable?: boolean | "auto";
  searchPlaceholder?: string;
}

const SELECT_AUTO_SEARCH_THRESHOLD = 10;
const SELECT_MAX_RENDERED_OPTIONS = 100;

export function Select<T extends string | number = string>({
  value,
  onChange,
  options,
  id,
  ariaLabel,
  ariaLabelledBy,
  placeholder,
  disabled = false,
  className = "",
  menuClassName = "",
  align = "left",
  minMenuWidth,
  emptyText,
  searchable = "auto",
  searchPlaceholder,
}: SelectProps<T>) {
  const listboxId = useId();
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(-1);
  const [searchQuery, setSearchQuery] = useState("");
  const [menuPos, setMenuPos] = useState<FloatingMenuPosition | null>(null);

  const isSearchable =
    searchable === true ||
    (searchable === "auto" && options.length > SELECT_AUTO_SEARCH_THRESHOLD);

  const selectedOption = useMemo(
    () => options.find((o) => o.value === value) ?? null,
    [options, value]
  );

  const filteredOptions = useMemo(() => {
    if (!isSearchable) return options;
    const terms = searchQuery
      .trim()
      .toLowerCase()
      .split(/\s+/)
      .filter(Boolean);
    if (terms.length === 0) return options;
    return options.filter((opt) => {
      const hay = `${opt.label} ${opt.description || ""} ${String(opt.value)}`.toLowerCase();
      return terms.every((term) => hay.includes(term));
    });
  }, [isSearchable, options, searchQuery]);

  const visibleOptions = useMemo(
    () =>
      filteredOptions.length > SELECT_MAX_RENDERED_OPTIONS
        ? filteredOptions.slice(0, SELECT_MAX_RENDERED_OPTIONS)
        : filteredOptions,
    [filteredOptions]
  );

  const selectedVisibleIndex = useMemo(
    () => visibleOptions.findIndex((o) => o.value === value),
    [visibleOptions, value]
  );

  const findFirstEnabled = useCallback(() => {
    return visibleOptions.findIndex((o) => !o.disabled);
  }, [visibleOptions]);

  const findLastEnabled = useCallback(() => {
    for (let i = visibleOptions.length - 1; i >= 0; i--) {
      if (!visibleOptions[i].disabled) return i;
    }
    return -1;
  }, [visibleOptions]);

  const findNextEnabled = useCallback(
    (start: number, step: 1 | -1) => {
      if (visibleOptions.length === 0) return -1;
      for (let offset = 1; offset <= visibleOptions.length; offset++) {
        const idx =
          (start + step * offset + visibleOptions.length) %
          visibleOptions.length;
        if (!visibleOptions[idx].disabled) return idx;
      }
      return -1;
    },
    [visibleOptions]
  );

  const updatePosition = useCallback(() => {
    const trigger = triggerRef.current;
    if (!trigger) return;
    const rect = trigger.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    if (
      (rect.width === 0 && rect.height === 0) ||
      rect.bottom < 0 ||
      rect.top > vh
    ) {
      setOpen(false);
      return;
    }

    const gap = 6;
    const edgePad = 8;
    const desiredWidth = Math.max(rect.width, minMenuWidth ?? 0);
    const width = Math.min(desiredWidth, Math.max(120, vw - edgePad * 2));

    let left = align === "right" ? rect.right - width : rect.left;
    left = Math.max(edgePad, Math.min(left, vw - width - edgePad));

    const spaceBelow = Math.max(0, vh - rect.bottom - gap - edgePad);
    const spaceAbove = Math.max(0, rect.top - gap - edgePad);
    const maxMenuCap = isSearchable ? 330 : 280;
    const measuredHeight = menuRef.current
      ? Math.min(menuRef.current.scrollHeight + 10, maxMenuCap)
      : Math.min(
          Math.max(visibleOptions.length, 1) * 38 + (isSearchable ? 56 : 14),
          maxMenuCap
        );

    const flipTop =
      spaceBelow < Math.min(measuredHeight, 180) && spaceAbove > spaceBelow;

    if (flipTop) {
      setMenuPos({
        left,
        bottom: Math.max(edgePad, vh - rect.top + gap),
        width,
        maxHeight: Math.min(maxMenuCap, Math.max(110, spaceAbove)),
        placement: "top",
      });
    } else {
      setMenuPos({
        left,
        top: Math.max(edgePad, rect.bottom + gap),
        width,
        maxHeight: Math.min(maxMenuCap, Math.max(110, spaceBelow)),
        placement: "bottom",
      });
    }
  }, [align, minMenuWidth, visibleOptions.length, isSearchable]);

  useEffect(() => {
    if (disabled && open) setOpen(false);
  }, [disabled, open]);

  useLayoutEffect(() => {
    if (!open) {
      setMenuPos(null);
      return;
    }
    updatePosition();
    const raf = window.requestAnimationFrame(updatePosition);
    return () => window.cancelAnimationFrame(raf);
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) return;
    const onResize = () => updatePosition();
    const onScroll = (e: Event) => {
      const target = e.target as Node | null;
      if (target && menuRef.current?.contains(target)) return;
      updatePosition();
    };
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (triggerRef.current?.contains(target)) return;
      if (menuRef.current?.contains(target)) return;
      const labels = triggerRef.current?.labels;
      if (labels) {
        for (let i = 0; i < labels.length; i++) {
          if (labels[i].contains(target)) return;
        }
      }
      setOpen(false);
    };
    const onWindowKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        e.stopImmediatePropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };

    window.addEventListener("resize", onResize);
    window.addEventListener("scroll", onScroll, true);
    document.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("keydown", onWindowKeyDown, true);
    return () => {
      window.removeEventListener("resize", onResize);
      window.removeEventListener("scroll", onScroll, true);
      document.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("keydown", onWindowKeyDown, true);
    };
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) {
      setSearchQuery("");
      return;
    }
    if (!isSearchable) return;
    const raf = window.requestAnimationFrame(() => {
      searchInputRef.current?.focus({ preventScroll: true });
    });
    return () => window.cancelAnimationFrame(raf);
  }, [open, isSearchable]);

  useEffect(() => {
    if (!open || activeIndex < 0) return;
    optionRefs.current[activeIndex]?.scrollIntoView({ block: "nearest" });
  }, [open, activeIndex]);

  const openMenu = useCallback(
    (initialIdx?: number) => {
      if (disabled) return;
      setSearchQuery("");
      const targetIdx =
        typeof initialIdx === "number" && initialIdx >= 0
          ? initialIdx
          : selectedVisibleIndex >= 0 && !visibleOptions[selectedVisibleIndex]?.disabled
            ? selectedVisibleIndex
            : findFirstEnabled();
      setActiveIndex(targetIdx);
      setOpen(true);
    },
    [disabled, selectedVisibleIndex, visibleOptions, findFirstEnabled]
  );

  const commitValue = useCallback(
    (nextVal: T) => {
      if (nextVal !== value) onChange(nextVal);
      setOpen(false);
      triggerRef.current?.focus();
    },
    [value, onChange]
  );

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (disabled) return;
    const inSearchInput = e.target instanceof HTMLInputElement;
    if (!open) {
      if (e.key === "ArrowDown" || e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        openMenu();
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        openMenu(
          selectedVisibleIndex >= 0 && !visibleOptions[selectedVisibleIndex]?.disabled
            ? selectedVisibleIndex
            : findLastEnabled()
        );
      } else if (e.key === "Home") {
        e.preventDefault();
        openMenu(findFirstEnabled());
      } else if (e.key === "End") {
        e.preventDefault();
        openMenu(findLastEnabled());
      }
      return;
    }

    switch (e.key) {
      case "ArrowDown": {
        e.preventDefault();
        const next =
          activeIndex < 0
            ? findFirstEnabled()
            : findNextEnabled(activeIndex, 1);
        if (next >= 0) setActiveIndex(next);
        break;
      }
      case "ArrowUp": {
        e.preventDefault();
        const prev =
          activeIndex < 0
            ? findLastEnabled()
            : findNextEnabled(activeIndex, -1);
        if (prev >= 0) setActiveIndex(prev);
        break;
      }
      case "Home": {
        if (inSearchInput) break;
        e.preventDefault();
        const first = findFirstEnabled();
        if (first >= 0) setActiveIndex(first);
        break;
      }
      case "End": {
        if (inSearchInput) break;
        e.preventDefault();
        const last = findLastEnabled();
        if (last >= 0) setActiveIndex(last);
        break;
      }
      case " ": {
        if (inSearchInput) break;
        e.preventDefault();
        const chosen = visibleOptions[activeIndex];
        if (chosen && !chosen.disabled) {
          commitValue(chosen.value);
        } else {
          setOpen(false);
        }
        break;
      }
      case "Enter": {
        e.preventDefault();
        const chosen = visibleOptions[activeIndex];
        if (chosen && !chosen.disabled) {
          commitValue(chosen.value);
        } else {
          setOpen(false);
        }
        break;
      }
      case "Escape": {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        triggerRef.current?.focus();
        break;
      }
      case "Tab": {
        setOpen(false);
        break;
      }
    }
  };

  return (
    <>
      <button
        ref={triggerRef}
        id={id}
        type="button"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listboxId : undefined}
        aria-activedescendant={
          open && activeIndex >= 0 ? `${listboxId}-opt-${activeIndex}` : undefined
        }
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledBy}
        disabled={disabled}
        onClick={() => {
          if (disabled) return;
          if (open) setOpen(false);
          else openMenu();
        }}
        onKeyDown={handleKeyDown}
        className={`select-trigger ${className}`}
      >
        <span className="flex min-w-0 flex-1 items-center gap-2">
          {selectedOption?.icon && (
            <span className="flex shrink-0 items-center text-[var(--muted)]">
              {selectedOption.icon}
            </span>
          )}
          <span
            className={`truncate ${
              selectedOption ? "text-[var(--ink)]" : "text-[var(--muted)]"
            }`}
          >
            {selectedOption ? selectedOption.label : placeholder || ""}
          </span>
          {selectedOption?.badge && (
            <span className="shrink-0">{selectedOption.badge}</span>
          )}
        </span>
        <ChevronDown
          className={`h-3.5 w-3.5 shrink-0 transition-transform duration-150 ${
            open ? "rotate-180 text-[var(--brand-ink)]" : "text-[var(--muted)]"
          }`}
          aria-hidden="true"
        />
      </button>

      {open &&
        menuPos &&
        typeof document !== "undefined" &&
        createPortal(
          <div
            ref={menuRef}
            id={listboxId}
            role="listbox"
            aria-label={ariaLabel}
            aria-labelledby={ariaLabelledBy}
            data-placement={menuPos.placement}
            tabIndex={-1}
            onKeyDown={handleKeyDown}
            onClick={(e) => e.stopPropagation()}
            style={{
              position: "fixed",
              left: `${menuPos.left}px`,
              top: menuPos.top !== undefined ? `${menuPos.top}px` : undefined,
              bottom:
                menuPos.bottom !== undefined ? `${menuPos.bottom}px` : undefined,
              width: `${menuPos.width}px`,
              maxHeight: `${menuPos.maxHeight}px`,
            }}
            className={`select-menu z-[95] flex flex-col overflow-hidden ${menuClassName}`}
          >
            {isSearchable && (
              <div className="shrink-0 border-b border-[var(--line)] p-1.5">
                <div className="relative">
                  <Search
                    aria-hidden="true"
                    className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--muted)]"
                  />
                  <input
                    ref={searchInputRef}
                    type="text"
                    value={searchQuery}
                    onChange={(e) => {
                      setSearchQuery(e.target.value);
                      setActiveIndex(0);
                    }}
                    placeholder={searchPlaceholder || t("搜索选项…")}
                    className="field-input w-full py-1 pl-8 pr-7 text-xs"
                  />
                  {searchQuery && (
                    <button
                      type="button"
                      aria-label={t("清空搜索")}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => {
                        setSearchQuery("");
                        setActiveIndex(0);
                        searchInputRef.current?.focus();
                      }}
                      className="absolute right-1.5 top-1/2 -translate-y-1/2 rounded-md p-0.5 text-[var(--muted)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  )}
                </div>
              </div>
            )}

            <div className="min-h-0 flex-1 overflow-y-auto">
              {visibleOptions.length === 0 ? (
                <div className="px-3 py-2.5 text-center text-xs text-[var(--muted)]">
                  {searchQuery.trim()
                    ? t("没有匹配的选项")
                    : emptyText || t("暂无可选项")}
                </div>
              ) : (
                <>
                  {visibleOptions.map((opt, idx) => {
                    const isSelected = opt.value === value;
                    const isActive = idx === activeIndex;
                    return (
                      <button
                        key={String(opt.value)}
                        ref={(el) => {
                          optionRefs.current[idx] = el;
                        }}
                        id={`${listboxId}-opt-${idx}`}
                        type="button"
                        role="option"
                        aria-selected={isSelected}
                        aria-disabled={opt.disabled || undefined}
                        disabled={opt.disabled}
                        onMouseEnter={() => {
                          if (!opt.disabled) setActiveIndex(idx);
                        }}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={(e) => {
                          e.stopPropagation();
                          if (!opt.disabled) commitValue(opt.value);
                        }}
                        className={`flex min-h-[36px] w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-xs transition-colors sm:text-sm ${
                          opt.disabled
                            ? "cursor-not-allowed text-[var(--muted)] opacity-45"
                            : isSelected
                              ? isActive
                                ? "bg-[var(--brand-soft)] font-medium text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
                                : "bg-[var(--brand-soft)] font-medium text-[var(--brand-ink)]"
                              : isActive
                                ? "bg-[var(--surface-2)] text-[var(--ink)]"
                                : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                        }`}
                      >
                        {opt.icon && (
                          <span
                            className={`flex shrink-0 items-center ${
                              isSelected
                                ? "text-[var(--brand-ink)]"
                                : "text-[var(--muted)]"
                            }`}
                          >
                            {opt.icon}
                          </span>
                        )}
                        <span className="min-w-0 flex-1">
                          <span className="block truncate">{opt.label}</span>
                          {opt.description && (
                            <span className="block truncate text-[11px] font-normal text-[var(--muted)]">
                              {opt.description}
                            </span>
                          )}
                        </span>
                        {opt.badge && (
                          <span className="shrink-0">{opt.badge}</span>
                        )}
                        <span
                          className="flex h-3.5 w-3.5 shrink-0 items-center justify-center"
                          aria-hidden="true"
                        >
                          {isSelected && (
                            <Check className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
                          )}
                        </span>
                      </button>
                    );
                  })}
                  {filteredOptions.length > SELECT_MAX_RENDERED_OPTIONS && (
                    <div className="border-t border-[var(--line)] px-3 py-1.5 text-center text-[11px] text-[var(--muted)] tabular-nums">
                      {t(
                        "仅展示前 {0} / 共 {1} 项，请输入关键词筛选",
                        SELECT_MAX_RENDERED_OPTIONS,
                        filteredOptions.length
                      )}
                    </div>
                  )}
                </>
              )}
            </div>
          </div>,
          document.body
        )}
    </>
  );
}

function formatBytesInUnit(bytes: number, unit: number): string {
  if (bytes < 0) return "";
  if (bytes === 0) return "0";
  return String(Number((bytes / unit).toPrecision(8)));
}

export function LimitsEditor({
  value,
  onChange,
  ceiling,
  disabled = false,
}: {
  value: GroupLimits;
  onChange: (next: GroupLimits) => void;
  ceiling?: GroupLimits | null;
  disabled?: boolean;
}) {
  const initialUnit =
    (value.download_bytes > 0 && value.download_bytes % GiB === 0) ||
    (value.upload_bytes > 0 && value.upload_bytes % GiB === 0) ||
    (value.download_bytes <= 0 && value.upload_bytes <= 0)
      ? GiB
      : MiB;
  const [unit, setUnit] = useState<number>(initialUnit);
  const [focusedField, setFocusedField] = useState<
    "tasks" | "dl" | "ul" | null
  >(null);

  const [tasksDraft, setTasksDraft] = useState<string>(() =>
    value.tasks < 0 ? "" : String(value.tasks)
  );
  const [dlDraft, setDlDraft] = useState<string>(() =>
    formatBytesInUnit(value.download_bytes, initialUnit)
  );
  const [ulDraft, setUlDraft] = useState<string>(() =>
    formatBytesInUnit(value.upload_bytes, initialUnit)
  );

  // Sync external value or unit changes into draft strings when not actively editing that field.
  useEffect(() => {
    if (focusedField !== "tasks") {
      setTasksDraft(value.tasks < 0 ? "" : String(value.tasks));
    }
  }, [value.tasks, focusedField]);

  useEffect(() => {
    if (focusedField !== "dl") {
      setDlDraft(formatBytesInUnit(value.download_bytes, unit));
    }
  }, [value.download_bytes, unit, focusedField]);

  useEffect(() => {
    if (focusedField !== "ul") {
      setUlDraft(formatBytesInUnit(value.upload_bytes, unit));
    }
  }, [value.upload_bytes, unit, focusedField]);

  const tasksUnlimited = value.tasks < 0;
  const dlUnlimited = value.download_bytes < 0;
  const ulUnlimited = value.upload_bytes < 0;

  const tasksCap = ceiling && ceiling.tasks >= 0 ? ceiling.tasks : null;
  const dlCap =
    ceiling && ceiling.download_bytes >= 0 ? ceiling.download_bytes : null;
  const ulCap =
    ceiling && ceiling.upload_bytes >= 0 ? ceiling.upload_bytes : null;

  const tasksExceeded =
    tasksCap !== null && (value.tasks < 0 || value.tasks > tasksCap);
  const dlExceeded =
    dlCap !== null &&
    (value.download_bytes < 0 || value.download_bytes > dlCap);
  const ulExceeded =
    ulCap !== null && (value.upload_bytes < 0 || value.upload_bytes > ulCap);

  const handleTasksChange = (raw: string) => {
    setTasksDraft(raw);
    const trimmed = raw.trim();
    if (!trimmed) {
      if (value.tasks !== 0) onChange({ ...value, tasks: 0 });
      return;
    }
    const parsed = Number(trimmed);
    if (Number.isFinite(parsed) && parsed >= 0) {
      const next = Math.floor(parsed);
      if (next !== value.tasks) onChange({ ...value, tasks: next });
    }
  };

  const commitTasksDraft = () => {
    if (tasksUnlimited) return;
    const trimmed = tasksDraft.trim();
    if (trimmed === "") {
      if (value.tasks !== 0) onChange({ ...value, tasks: 0 });
      setTasksDraft("0");
      return;
    }
    const parsed = Number(trimmed);
    if (Number.isFinite(parsed) && parsed >= 0) {
      const next = Math.floor(parsed);
      if (next !== value.tasks) onChange({ ...value, tasks: next });
      setTasksDraft(String(next));
      return;
    }
    // Revert invalid non-empty text back to the current valid value instead of zeroing.
    setTasksDraft(String(value.tasks));
  };

  const handleTasksBlur = () => {
    setFocusedField(null);
    commitTasksDraft();
  };

  const handleBytesChange = (
    field: "download_bytes" | "upload_bytes",
    raw: string
  ) => {
    if (field === "download_bytes") setDlDraft(raw);
    else setUlDraft(raw);
    const trimmed = raw.trim();
    if (!trimmed) {
      if (value[field] !== 0) onChange({ ...value, [field]: 0 });
      return;
    }
    if (trimmed === ".") return;
    const parsed = Number(trimmed);
    if (Number.isFinite(parsed) && parsed >= 0) {
      const nextBytes = Math.max(0, Math.round(parsed * unit));
      if (nextBytes !== value[field]) {
        onChange({ ...value, [field]: nextBytes });
      }
    }
  };

  const commitBytesDraft = (field: "download_bytes" | "upload_bytes") => {
    const isDl = field === "download_bytes";
    if (isDl ? dlUnlimited : ulUnlimited) return;
    const setDraft = isDl ? setDlDraft : setUlDraft;
    const raw = (isDl ? dlDraft : ulDraft).trim();
    if (raw === "") {
      if (value[field] !== 0) onChange({ ...value, [field]: 0 });
      setDraft("0");
      return;
    }
    if (raw === ".") {
      setDraft(formatBytesInUnit(value[field], unit));
      return;
    }
    const parsed = Number(raw);
    if (Number.isFinite(parsed) && parsed >= 0) {
      const nextBytes = Math.round(parsed * unit);
      if (nextBytes !== value[field]) {
        onChange({ ...value, [field]: nextBytes });
      }
      setDraft(formatBytesInUnit(nextBytes, unit));
      return;
    }
    // Revert invalid non-empty text back to the current valid value instead of zeroing.
    setDraft(formatBytesInUnit(value[field], unit));
  };

  const handleBytesBlur = (field: "download_bytes" | "upload_bytes") => {
    setFocusedField(null);
    commitBytesDraft(field);
  };

  return (
    <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
      <div className="space-y-1.5">
        <div className="flex items-center justify-between gap-2 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月任务数")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              disabled={disabled}
              checked={tasksUnlimited}
              className="accent-[var(--brand)]"
              onChange={(e) => {
                const next = e.target.checked
                  ? -1
                  : tasksCap !== null
                    ? Math.min(100, tasksCap)
                    : 100;
                onChange({ ...value, tasks: next });
                setTasksDraft(next < 0 ? "" : String(next));
              }}
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="text"
          inputMode="numeric"
          disabled={disabled || tasksUnlimited}
          aria-invalid={tasksExceeded || undefined}
          placeholder={tasksUnlimited ? t("不限") : "0"}
          value={tasksUnlimited ? "" : tasksDraft}
          onFocus={() => setFocusedField("tasks")}
          onChange={(e) => handleTasksChange(e.target.value)}
          onBlur={handleTasksBlur}
          onKeyDown={(e) => {
            if (e.key === "Enter") commitTasksDraft();
          }}
          className="field-input tabular-nums"
        />
        {ceiling && (
          <div
            className={`text-[11px] tabular-nums ${
              tasksExceeded ? "font-medium text-[var(--bad)]" : "text-[var(--muted)]"
            }`}
          >
            {tasksExceeded
              ? t("超出实例上限（{0}）", tasksCap!)
              : tasksCap !== null
                ? t("实例上限：{0}", tasksCap)
                : t("实例上限：不限")}
          </div>
        )}
      </div>

      <div className="space-y-1">
        <span className="block text-xs font-medium text-[var(--ink-2)]">
          {t("流量单位")}
        </span>
        <Select
          ariaLabel={t("流量单位")}
          disabled={disabled}
          value={unit}
          onChange={(nextUnit) => {
            setUnit(nextUnit);
            setDlDraft(formatBytesInUnit(value.download_bytes, nextUnit));
            setUlDraft(formatBytesInUnit(value.upload_bytes, nextUnit));
          }}
          options={[
            { value: GiB, label: "GiB" },
            { value: MiB, label: "MiB" },
            { value: 1, label: t("字节 (B)") },
          ]}
        />
      </div>

      <div className="space-y-1.5">
        <div className="flex items-center justify-between gap-2 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月下载额度")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              disabled={disabled}
              checked={dlUnlimited}
              className="accent-[var(--brand)]"
              onChange={(e) => {
                const next = e.target.checked
                  ? -1
                  : dlCap !== null
                    ? Math.min(10 * GiB, dlCap)
                    : 10 * GiB;
                onChange({ ...value, download_bytes: next });
                setDlDraft(formatBytesInUnit(next, unit));
              }}
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="text"
          inputMode="decimal"
          disabled={disabled || dlUnlimited}
          aria-invalid={dlExceeded || undefined}
          placeholder={dlUnlimited ? t("不限") : "0"}
          value={dlUnlimited ? "" : dlDraft}
          onFocus={() => setFocusedField("dl")}
          onChange={(e) => handleBytesChange("download_bytes", e.target.value)}
          onBlur={() => handleBytesBlur("download_bytes")}
          onKeyDown={(e) => {
            if (e.key === "Enter") commitBytesDraft("download_bytes");
          }}
          className="field-input tabular-nums"
        />
        {ceiling && (
          <div
            className={`text-[11px] tabular-nums ${
              dlExceeded ? "font-medium text-[var(--bad)]" : "text-[var(--muted)]"
            }`}
          >
            {dlExceeded
              ? t("超出实例上限（{0}）", formatBytes(dlCap!))
              : dlCap !== null
                ? t("实例上限：{0}", formatBytes(dlCap))
                : t("实例上限：不限")}
          </div>
        )}
      </div>

      <div className="space-y-1.5">
        <div className="flex items-center justify-between gap-2 text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月上传额度")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              disabled={disabled}
              checked={ulUnlimited}
              className="accent-[var(--brand)]"
              onChange={(e) => {
                const next = e.target.checked
                  ? -1
                  : ulCap !== null
                    ? Math.min(10 * GiB, ulCap)
                    : 10 * GiB;
                onChange({ ...value, upload_bytes: next });
                setUlDraft(formatBytesInUnit(next, unit));
              }}
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="text"
          inputMode="decimal"
          disabled={disabled || ulUnlimited}
          aria-invalid={ulExceeded || undefined}
          placeholder={ulUnlimited ? t("不限") : "0"}
          value={ulUnlimited ? "" : ulDraft}
          onFocus={() => setFocusedField("ul")}
          onChange={(e) => handleBytesChange("upload_bytes", e.target.value)}
          onBlur={() => handleBytesBlur("upload_bytes")}
          onKeyDown={(e) => {
            if (e.key === "Enter") commitBytesDraft("upload_bytes");
          }}
          className="field-input tabular-nums"
        />
        {ceiling && (
          <div
            className={`text-[11px] tabular-nums ${
              ulExceeded ? "font-medium text-[var(--bad)]" : "text-[var(--muted)]"
            }`}
          >
            {ulExceeded
              ? t("超出实例上限（{0}）", formatBytes(ulCap!))
              : ulCap !== null
                ? t("实例上限：{0}", formatBytes(ulCap))
                : t("实例上限：不限")}
          </div>
        )}
      </div>
    </div>
  );
}
