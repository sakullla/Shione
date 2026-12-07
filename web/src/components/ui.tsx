import React, {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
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
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { GiB, MiB, type Tone } from "@/lib/format";
import type { GroupLimits } from "@/types/api";

const BADGE_CLASSES: Record<Tone | "brand", string> = {
  ok: "bg-[var(--ok-soft)] text-[var(--ok)] border-[var(--ok-line)]",
  warn: "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn-line)]",
  bad: "bg-[var(--bad-soft)] text-[var(--bad)] border-[var(--bad-line)]",
  info: "bg-[var(--info-soft)] text-[var(--info)] border-[var(--info-line)]",
  brand: "bg-[var(--brand-soft)] text-[var(--brand-ink)] border-[var(--brand-line)]",
  neutral: "bg-[var(--surface-2)] text-[var(--ink-2)] border-[var(--line)]",
};

export function Badge({
  children,
  tone = "neutral",
  className = "",
}: {
  children: React.ReactNode;
  tone?: Tone | "brand";
  className?: string;
}) {
  return (
    <span
      className={`inline-flex max-w-full shrink-0 items-center gap-1 whitespace-nowrap rounded-full border px-2 py-0.5 text-xs font-medium leading-tight ${BADGE_CLASSES[tone]} ${className}`}
    >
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
      className={`card-surface rounded-2xl ${noPadding ? "" : "p-4 sm:p-5"} ${className}`}
    >
      {(title || actions) && (
        <div
          className={`flex flex-wrap items-start justify-between gap-3 ${
            noPadding ? "border-b border-[var(--line)] px-4 py-3.5 sm:px-5 sm:py-4" : "mb-4"
          }`}
        >
          <div className="min-w-0 max-w-full">
            {title && (
              <h2 className="break-words text-base font-semibold tracking-tight text-[var(--ink)]">
                {title}
              </h2>
            )}
            {subtitle && (
              <p className="mt-0.5 break-words text-xs leading-relaxed text-[var(--muted)]">
                {subtitle}
              </p>
            )}
          </div>
          {actions && <div className="flex max-w-full flex-wrap items-center gap-2">{actions}</div>}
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
            className="mb-1.5 inline-flex items-center gap-1 text-xs font-medium text-[var(--muted)] transition-colors hover:text-[var(--brand-ink)]"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            {backLabel}
          </a>
        )}
        <h1 className="break-words text-xl font-semibold tracking-tight text-[var(--ink)] sm:text-2xl">
          {title}
        </h1>
        {subtitle && (
          <p className="mt-1 break-words text-sm text-[var(--muted)]">{subtitle}</p>
        )}
      </div>
      {actions && (
        <div className="flex max-w-full flex-wrap items-center gap-2">{actions}</div>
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
      className={`flex flex-col gap-3 rounded-xl border px-3.5 py-3 text-sm sm:flex-row sm:items-start sm:justify-between ${styles[tone]} ${className}`}
    >
      <div className="flex min-w-0 flex-1 items-start gap-2.5">
        <span className="mt-0.5">{icon}</span>
        <div className="min-w-0 flex-1 space-y-1">
          {title && <div className="break-words font-medium">{title}</div>}
          {children && (
            <div className="break-words text-xs leading-relaxed text-[var(--ink-2)]">
              {children}
            </div>
          )}
        </div>
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2 sm:shrink-0">{actions}</div>}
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
        className={`relative mt-0.5 inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors ${
          checked
            ? "border-transparent bg-[var(--brand)]"
            : "border-[var(--line-strong)] bg-[var(--surface-3)]"
        }`}
      >
        <span
          className={`inline-block h-3.5 w-3.5 rounded-full bg-white shadow-xs transition-transform ${
            checked ? "translate-x-4" : "translate-x-0.5"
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
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
    };
    const prevOverflow = document.body.style.overflow;
    window.addEventListener("keydown", onKey);
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prevOverflow;
    };
  }, [open, onClose]);

  if (!open || typeof document === "undefined") return null;

  const widthClass = {
    sm: "max-w-md",
    md: "max-w-xl",
    lg: "max-w-2xl",
    xl: "max-w-4xl",
  }[size];

  return createPortal(
    <div
      className="fixed inset-0 z-[70] flex items-center justify-center bg-black/55 p-3 backdrop-blur-[3px] sm:p-5"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className={`flex max-h-[90vh] w-full flex-col overflow-hidden rounded-2xl border border-[var(--line)] bg-[var(--surface)] shadow-[var(--shadow-lg)] ${widthClass}`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex shrink-0 items-start justify-between gap-3 border-b border-[var(--line)] px-4 py-3.5 sm:px-5 sm:py-4">
          <div className="min-w-0">
            <h2 className="break-words text-base font-semibold tracking-tight text-[var(--ink)]">{title}</h2>
            {subtitle && (
              <p className="mt-0.5 break-words text-xs text-[var(--muted)]">{subtitle}</p>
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

        <div className="flex-1 overflow-y-auto px-4 py-3.5 sm:px-5 sm:py-4">{children}</div>

        {footer && (
          <div className="flex shrink-0 flex-wrap items-center justify-end gap-2.5 border-t border-[var(--line)] bg-[var(--surface)] px-4 py-3 sm:px-5 sm:py-3.5">
            {footer}
          </div>
        )}
      </div>
    </div>,
    document.body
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
    <div className="flex flex-col items-center justify-center rounded-2xl border border-dashed border-[var(--line-strong)] bg-[var(--surface)] px-6 py-12 text-center">
      {icon && (
        <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-2xl bg-[var(--surface-2)] text-[var(--muted)]">
          {icon}
        </div>
      )}
      <h3 className="text-sm font-semibold text-[var(--ink)]">{title}</h3>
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
            <div key={i} className="skeleton-box h-20 rounded-2xl" />
          ))}
        </div>
      )}
      <div className="skeleton-box h-56 rounded-2xl" />
      <div className="skeleton-box h-32 rounded-2xl" />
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
}

interface SelectMenuPosition {
  left: number;
  top?: number;
  bottom?: number;
  width: number;
  maxHeight: number;
  placement: "bottom" | "top";
}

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
}: SelectProps<T>) {
  const listboxId = useId();
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(-1);
  const [menuPos, setMenuPos] = useState<SelectMenuPosition | null>(null);

  const selectedIndex = options.findIndex((o) => o.value === value);
  const selectedOption = selectedIndex >= 0 ? options[selectedIndex] : null;

  const findFirstEnabled = useCallback(() => {
    return options.findIndex((o) => !o.disabled);
  }, [options]);

  const findLastEnabled = useCallback(() => {
    for (let i = options.length - 1; i >= 0; i--) {
      if (!options[i].disabled) return i;
    }
    return -1;
  }, [options]);

  const findNextEnabled = useCallback(
    (start: number, step: 1 | -1) => {
      if (options.length === 0) return -1;
      for (let offset = 1; offset <= options.length; offset++) {
        const idx = (start + step * offset + options.length) % options.length;
        if (!options[idx].disabled) return idx;
      }
      return -1;
    },
    [options]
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
    const measuredHeight = menuRef.current
      ? Math.min(menuRef.current.scrollHeight + 10, 280)
      : Math.min(Math.max(options.length, 1) * 38 + 14, 280);

    const flipTop =
      spaceBelow < Math.min(measuredHeight, 180) && spaceAbove > spaceBelow;

    if (flipTop) {
      setMenuPos({
        left,
        bottom: Math.max(edgePad, vh - rect.top + gap),
        width,
        maxHeight: Math.min(280, Math.max(110, spaceAbove)),
        placement: "top",
      });
    } else {
      setMenuPos({
        left,
        top: Math.max(edgePad, rect.bottom + gap),
        width,
        maxHeight: Math.min(280, Math.max(110, spaceBelow)),
        placement: "bottom",
      });
    }
  }, [align, minMenuWidth, options.length]);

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
    if (!open || activeIndex < 0) return;
    optionRefs.current[activeIndex]?.scrollIntoView({ block: "nearest" });
  }, [open, activeIndex]);

  const openMenu = useCallback(
    (initialIdx?: number) => {
      if (disabled) return;
      const targetIdx =
        typeof initialIdx === "number" && initialIdx >= 0
          ? initialIdx
          : selectedIndex >= 0 && !options[selectedIndex]?.disabled
            ? selectedIndex
            : findFirstEnabled();
      setActiveIndex(targetIdx);
      setOpen(true);
    },
    [disabled, selectedIndex, options, findFirstEnabled]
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
    if (!open) {
      if (e.key === "ArrowDown" || e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        openMenu();
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        openMenu(
          selectedIndex >= 0 && !options[selectedIndex]?.disabled
            ? selectedIndex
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
        const chosen = options[activeIndex];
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
            className={`select-menu z-[95] overflow-y-auto ${menuClassName}`}
          >
            {options.length === 0 ? (
              <div className="px-3 py-2.5 text-center text-xs text-[var(--muted)]">
                {emptyText || t("暂无可选项")}
              </div>
            ) : (
              options.map((opt, idx) => {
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
                    className={`flex min-h-[34px] w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs transition-colors sm:text-[13px] ${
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
              })
            )}
          </div>,
          document.body
        )}
    </>
  );
}

export function LimitsEditor({
  value,
  onChange,
}: {
  value: GroupLimits;
  onChange: (next: GroupLimits) => void;
}) {
  const initialUnit =
    (value.download_bytes > 0 && value.download_bytes % GiB === 0) ||
    (value.upload_bytes > 0 && value.upload_bytes % GiB === 0) ||
    (value.download_bytes <= 0 && value.upload_bytes <= 0)
      ? GiB
      : MiB;
  const [unit, setUnit] = React.useState<number>(initialUnit);

  const tasksUnlimited = value.tasks < 0;
  const dlUnlimited = value.download_bytes < 0;
  const ulUnlimited = value.upload_bytes < 0;

  const toUnitStr = (bytes: number) => {
    if (bytes < 0) return "";
    if (bytes === 0) return "0";
    return String(Number((bytes / unit).toPrecision(8)));
  };

  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <div className="space-y-1">
        <div className="flex items-center justify-between text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月任务数")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              checked={tasksUnlimited}
              onChange={(e) =>
                onChange({ ...value, tasks: e.target.checked ? -1 : 100 })
              }
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="number"
          min={0}
          step={1}
          disabled={tasksUnlimited}
          placeholder={tasksUnlimited ? t("不限") : "0"}
          value={tasksUnlimited ? "" : value.tasks}
          onChange={(e) =>
            onChange({
              ...value,
              tasks: Math.max(0, Math.floor(Number(e.target.value) || 0)),
            })
          }
          className="field-input tabular-nums"
        />
      </div>

      <div className="space-y-1">
        <span className="block text-xs font-medium text-[var(--ink-2)]">
          {t("流量单位")}
        </span>
        <Select
          ariaLabel={t("流量单位")}
          value={unit}
          onChange={setUnit}
          options={[
            { value: GiB, label: "GiB" },
            { value: MiB, label: "MiB" },
            { value: 1, label: t("字节 (B)") },
          ]}
        />
      </div>

      <div className="space-y-1">
        <div className="flex items-center justify-between text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月下载额度")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              checked={dlUnlimited}
              onChange={(e) =>
                onChange({
                  ...value,
                  download_bytes: e.target.checked ? -1 : 10 * GiB,
                })
              }
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="number"
          min={0}
          step="any"
          disabled={dlUnlimited}
          placeholder={dlUnlimited ? t("不限") : "0"}
          value={toUnitStr(value.download_bytes)}
          onChange={(e) =>
            onChange({
              ...value,
              download_bytes: Math.max(
                0,
                Math.round((Number(e.target.value) || 0) * unit)
              ),
            })
          }
          className="field-input tabular-nums"
        />
      </div>

      <div className="space-y-1">
        <div className="flex items-center justify-between text-xs font-medium text-[var(--ink-2)]">
          <span>{t("月上传额度")}</span>
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[var(--muted)]">
            <input
              type="checkbox"
              checked={ulUnlimited}
              onChange={(e) =>
                onChange({
                  ...value,
                  upload_bytes: e.target.checked ? -1 : 10 * GiB,
                })
              }
            />
            {t("不限")}
          </label>
        </div>
        <input
          type="number"
          min={0}
          step="any"
          disabled={ulUnlimited}
          placeholder={ulUnlimited ? t("不限") : "0"}
          value={toUnitStr(value.upload_bytes)}
          onChange={(e) =>
            onChange({
              ...value,
              upload_bytes: Math.max(
                0,
                Math.round((Number(e.target.value) || 0) * unit)
              ),
            })
          }
          className="field-input tabular-nums"
        />
      </div>
    </div>
  );
}
