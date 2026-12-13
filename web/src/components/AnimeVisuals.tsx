import React from "react";

/** Signature 4-point anime starlight glint (✦) */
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
      <path d="M12 2L14.3 9.7L22 12L14.3 14.3L12 22L9.7 14.3L2 12L9.7 9.7L12 2Z" />
    </svg>
  );
}

/**
 * Bespoke offline Modern-Anime crystalline telemetry illustration for the
 * Login / Setup showcase. Zero external URLs, fully theme-reactive via CSS vars.
 */
export function ShioneHeroArt({ className = "" }: { className?: string }) {
  return (
    <svg
      viewBox="0 0 420 300"
      fill="none"
      aria-hidden="true"
      className={className}
    >
      <defs>
        <linearGradient id="art-prism-1" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="var(--brand)" stopOpacity="0.9" />
          <stop offset="55%" stopColor="var(--brand-2)" stopOpacity="0.85" />
          <stop offset="100%" stopColor="var(--brand-3)" stopOpacity="0.85" />
        </linearGradient>
        <linearGradient id="art-prism-soft" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="var(--brand)" stopOpacity="0.22" />
          <stop offset="55%" stopColor="var(--brand-2)" stopOpacity="0.16" />
          <stop offset="100%" stopColor="var(--brand-3)" stopOpacity="0.14" />
        </linearGradient>
        <linearGradient id="art-wave-stroke" x1="0" y1="0" x2="1" y2="0">
          <stop offset="0%" stopColor="var(--brand)" stopOpacity="0.1" />
          <stop offset="30%" stopColor="var(--brand)" stopOpacity="0.95" />
          <stop offset="68%" stopColor="var(--brand-2)" stopOpacity="0.95" />
          <stop offset="100%" stopColor="var(--brand-3)" stopOpacity="0.2" />
        </linearGradient>
        <radialGradient id="art-halo" cx="50%" cy="48%" r="48%">
          <stop offset="0%" stopColor="var(--brand)" stopOpacity="0.28" />
          <stop offset="58%" stopColor="var(--brand-2)" stopOpacity="0.10" />
          <stop offset="100%" stopColor="var(--brand-2)" stopOpacity="0" />
        </radialGradient>
      </defs>

      {/* Ambient radial halo */}
      <circle cx="210" cy="146" r="132" fill="url(#art-halo)" />

      {/* Tactical outer orbital rings (Blue Archive / Star Rail halo aesthetic) */}
      <circle
        cx="210"
        cy="146"
        r="108"
        stroke="var(--brand)"
        strokeOpacity="0.20"
        strokeWidth="1"
        strokeDasharray="4 6"
      />
      <ellipse
        cx="210"
        cy="146"
        rx="148"
        ry="52"
        transform="rotate(-14 210 146)"
        stroke="url(#art-prism-1)"
        strokeOpacity="0.42"
        strokeWidth="1.25"
      />
      <ellipse
        cx="210"
        cy="146"
        rx="124"
        ry="42"
        transform="rotate(11 210 146)"
        stroke="var(--brand-2)"
        strokeOpacity="0.26"
        strokeWidth="1"
        strokeDasharray="6 4"
      />

      {/* Floating crystalline diamond prism center */}
      <g className="animate-float-slow">
        <polygon
          points="210,56 276,146 210,236 144,146"
          fill="url(#art-prism-soft)"
          stroke="url(#art-prism-1)"
          strokeWidth="1.5"
        />
        <polygon
          points="210,74 260,146 210,218 160,146"
          fill="var(--surface)"
          fillOpacity="0.55"
          stroke="var(--brand)"
          strokeOpacity="0.35"
          strokeWidth="1"
        />
        {/* Inner prism facet lines */}
        <line
          x1="210"
          y1="56"
          x2="210"
          y2="236"
          stroke="var(--brand)"
          strokeOpacity="0.18"
          strokeWidth="1"
        />
        <line
          x1="144"
          y1="146"
          x2="276"
          y2="146"
          stroke="var(--brand-2)"
          strokeOpacity="0.18"
          strokeWidth="1"
        />
      </g>

      {/* Flowing Shione acoustic tide telemetry waves */}
      <path
        d="M36 148 C 96 148, 122 98, 182 98 C 238 98, 260 192, 318 192 C 350 192, 368 164, 392 152"
        stroke="url(#art-wave-stroke)"
        strokeWidth="3.2"
        strokeLinecap="round"
      />
      <path
        d="M28 166 C 88 166, 134 114, 198 114 C 254 114, 272 178, 332 178 C 362 178, 376 158, 396 148"
        stroke="url(#art-wave-stroke)"
        strokeWidth="2.1"
        strokeOpacity="0.72"
        strokeLinecap="round"
      />
      <path
        d="M44 130 C 106 130, 140 174, 206 174 C 264 174, 286 122, 344 122 C 368 122, 382 134, 394 140"
        stroke="var(--brand-3)"
        strokeOpacity="0.45"
        strokeWidth="1.5"
        strokeDasharray="4 4"
        strokeLinecap="round"
      />

      {/* Telemetry node pulse dots on the orbit */}
      <g>
        <circle cx="114" cy="116" r="5" fill="var(--brand)" />
        <circle
          cx="114"
          cy="116"
          r="10"
          stroke="var(--brand)"
          strokeOpacity="0.35"
          strokeWidth="1.2"
        />
        <circle cx="312" cy="176" r="4.5" fill="var(--brand-2)" />
        <circle
          cx="312"
          cy="176"
          r="9"
          stroke="var(--brand-2)"
          strokeOpacity="0.35"
          strokeWidth="1.2"
        />
        <circle cx="292" cy="96" r="3.5" fill="var(--brand-3)" />
      </g>

      {/* Anime 4-point starlight glints */}
      <path
        d="M326 62 L329.5 70.5 L338 74 L329.5 77.5 L326 86 L322.5 77.5 L314 74 L322.5 70.5 Z"
        fill="var(--brand)"
        className="animate-twinkle"
      />
      <path
        d="M92 204 L94.5 210.5 L101 213 L94.5 215.5 L92 222 L89.5 215.5 L83 213 L89.5 210.5 Z"
        fill="var(--brand-2)"
        fillOpacity="0.88"
      />
      <path
        d="M348 214 L349.8 218.2 L354 220 L349.8 221.8 L348 226 L346.2 221.8 L342 220 L346.2 218.2 Z"
        fill="var(--brand-3)"
        fillOpacity="0.85"
      />

      {/* Minimal HUD corner reticles */}
      <g stroke="var(--brand)" strokeOpacity="0.45" strokeWidth="1.4">
        <path d="M24 38 V24 H38" />
        <path d="M382 24 H396 V38" />
        <path d="M24 262 V276 H38" />
        <path d="M382 276 H396 V262" />
      </g>

      {/* Subtle telemetry micro-labels */}
      <text
        x="38"
        y="40"
        fill="var(--muted)"
        fontSize="9.5"
        fontFamily="var(--font-mono)"
        letterSpacing="1.8"
      >
        SHIONE // PRISM.01
      </text>
      <text
        x="382"
        y="266"
        textAnchor="end"
        fill="var(--muted)"
        fontSize="9.5"
        fontFamily="var(--font-mono)"
        letterSpacing="1.6"
      >
        NODE TELEMETRY READY
      </text>
    </svg>
  );
}
