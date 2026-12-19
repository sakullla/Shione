import React from "react";
import {
  flagAtlasPosition,
  hasRegionalFlags,
  splitTextWithFlags,
} from "@/lib/flags";

const SIZE_STYLES = {
  xs: { width: 14, height: 10.5 },
  sm: { width: 16, height: 12 },
  md: { width: 18, height: 13.5 },
} as const;

export type FlagSize = keyof typeof SIZE_STYLES;

/**
 * Renders a crisp 4:3 rounded country flag directly from the offline
 * /assets/flags.png 26x26 sprite atlas so Windows/Linux Chrome never degrades
 * regional indicator emoji to raw monochrome two-letter codes.
 */
export function FlagSprite({
  code,
  size = "sm",
  decorative = true,
  className = "",
}: {
  code?: string | null;
  size?: FlagSize;
  decorative?: boolean;
  className?: string;
}) {
  const pos = flagAtlasPosition(code);
  if (!pos) return null;
  const dims = SIZE_STYLES[size];
  return (
    <span
      aria-hidden={decorative ? "true" : undefined}
      role={decorative ? undefined : "img"}
      aria-label={decorative ? undefined : pos.code}
      title={pos.code}
      className={`inline-block shrink-0 rounded-[2.5px] bg-no-repeat align-middle shadow-[inset_0_0_0_1px_rgba(15,23,42,0.18)] dark:shadow-[inset_0_0_0_1px_rgba(255,255,255,0.18)] ${className}`}
      style={{
        width: `${dims.width}px`,
        height: `${dims.height}px`,
        backgroundImage: "url('/assets/flags.png')",
        backgroundSize: "2600% 2600%",
        backgroundPosition: `${pos.bgPosX} ${pos.bgPosY}`,
      }}
    />
  );
}

/**
 * Renders text while upgrading any embedded regional-indicator flag emoji
 * (e.g. "🇭🇰 香港实验性 IEPL 专线 1") into crisp offline FlagSprite icons.
 */
export const FlagText = React.memo(function FlagText({
  text,
  size = "sm",
  className,
}: {
  text?: string | null;
  size?: FlagSize;
  className?: string;
}) {
  if (!text) return null;
  if (!hasRegionalFlags(text)) {
    return className ? <span className={className}>{text}</span> : <>{text}</>;
  }
  const segments = splitTextWithFlags(text);
  const content = segments.map((seg, idx) => {
    if (seg.type === "text") {
      return <React.Fragment key={idx}>{seg.value}</React.Fragment>;
    }
    const prev = segments[idx - 1];
    const next = segments[idx + 1];
    const padLeft = prev && prev.type === "text" && !/\s$/.test(prev.value);
    const padRight = next && next.type === "text" && !/^\s/.test(next.value);
    return (
      <FlagSprite
        key={idx}
        code={seg.code}
        size={size}
        className={`-mt-[1.5px] ${padLeft ? "ml-1" : ""} ${padRight ? "mr-1" : ""}`}
      />
    );
  });
  return className ? <span className={className}>{content}</span> : <>{content}</>;
});
