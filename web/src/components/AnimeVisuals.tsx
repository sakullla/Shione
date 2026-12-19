import React from "react";

/** Lightweight retained export for backward compatibility. */
export function StarGlint({
  className = "h-3.5 w-3.5",
}: {
  className?: string;
}) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="currentColor"
      aria-hidden="true"
      className={className}
    >
      <circle cx="12" cy="12" r="4" />
    </svg>
  );
}

/** Minimal offline tide wave motif retained for backward compatibility. */
export function ShioneHeroArt({ className = "" }: { className?: string }) {
  return (
    <svg
      viewBox="0 0 240 80"
      fill="none"
      aria-hidden="true"
      className={className}
    >
      <path
        d="M12 44 C 54 44, 72 22, 114 22 C 154 22, 174 58, 228 40"
        stroke="var(--brand)"
        strokeWidth="2.5"
        strokeLinecap="round"
        strokeOpacity="0.7"
      />
      <path
        d="M12 56 C 60 56, 86 34, 130 34 C 168 34, 188 60, 228 48"
        stroke="var(--brand-2)"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeOpacity="0.4"
      />
    </svg>
  );
}
