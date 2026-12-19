// Offline ISO-2 flag sprite helpers matching internal/regionflags/atlas.go
// (/assets/flags.png is a 26x26 sprite sheet of 48x36 4:3 flag tiles).

const REGIONAL_A = 0x1f1e6;
const REGIONAL_Z = 0x1f1ff;

function isRegionalIndicator(cp: number): boolean {
  return cp >= REGIONAL_A && cp <= REGIONAL_Z;
}

function isIgnorableModifier(cp: number): boolean {
  return (
    cp === 0xfe0f ||
    cp === 0xfe0e ||
    cp === 0x200d ||
    cp === 0x200b ||
    cp === 0x200c ||
    cp === 0xfeff
  );
}

/**
 * Canonicalizes a 2-letter ISO region code or a 2-rune regional indicator flag
 * emoji (e.g. "HK", "🇭🇰", "UK", "🇺🇰") into an uppercase 2-letter atlas code.
 * Matches internal/regionflags/atlas.go (UK -> GB).
 */
export function parseFlagCode(raw?: string | null): string | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed) return null;

  // Fast path: ASCII 2-letter ISO code
  if (/^[a-zA-Z]{2}$/.test(trimmed)) {
    const upper = trimmed.toUpperCase();
    return upper === "UK" ? "GB" : upper;
  }

  // Regional indicator pair (ignoring stray variation selectors)
  const chars = Array.from(trimmed);
  let first = -1;
  let second = -1;
  for (const ch of chars) {
    const cp = ch.codePointAt(0) ?? -1;
    if (isRegionalIndicator(cp)) {
      if (first < 0) {
        first = cp - REGIONAL_A;
      } else if (second < 0) {
        second = cp - REGIONAL_A;
        break;
      }
    } else if (!isIgnorableModifier(cp)) {
      return null;
    }
  }
  if (first < 0 || second < 0) return null;
  const code = String.fromCharCode(65 + first, 65 + second);
  return code === "UK" ? "GB" : code;
}

export interface FlagAtlasPosition {
  code: string;
  col: number;
  row: number;
  bgPosX: string;
  bgPosY: string;
}

/**
 * Computes exact CSS background-position percentages inside the 26x26
 * /assets/flags.png sprite sheet (col = second letter, row = first letter).
 */
export function flagAtlasPosition(raw?: string | null): FlagAtlasPosition | null {
  const code = parseFlagCode(raw);
  if (!code) return null;
  const row = code.charCodeAt(0) - 65;
  const col = code.charCodeAt(1) - 65;
  if (row < 0 || row > 25 || col < 0 || col > 25) return null;
  return {
    code,
    col,
    row,
    bgPosX: `${((col / 25) * 100).toFixed(4)}%`,
    bgPosY: `${((row / 25) * 100).toFixed(4)}%`,
  };
}

export type FlagTextSegment =
  | { type: "text"; value: string }
  | { type: "flag"; code: string; raw: string };

/**
 * Splits a string into alternating plain text and regional-indicator flag tokens
 * so browsers without color flag emoji (Windows/Linux Chrome) render crisp flags.
 */
export function splitTextWithFlags(text: string): FlagTextSegment[] {
  if (!text) return [];
  const chars = Array.from(text);
  const out: FlagTextSegment[] = [];
  let buf = "";

  const flush = () => {
    if (buf) {
      out.push({ type: "text", value: buf });
      buf = "";
    }
  };

  for (let i = 0; i < chars.length; ) {
    const cp = chars[i].codePointAt(0) ?? -1;
    if (isRegionalIndicator(cp)) {
      let j = i + 1;
      while (j < chars.length && isIgnorableModifier(chars[j].codePointAt(0) ?? -1)) {
        j++;
      }
      if (j < chars.length) {
        const cp2 = chars[j].codePointAt(0) ?? -1;
        if (isRegionalIndicator(cp2)) {
          let end = j + 1;
          while (
            end < chars.length &&
            isIgnorableModifier(chars[end].codePointAt(0) ?? -1)
          ) {
            end++;
          }
          flush();
          const raw = chars.slice(i, end).join("");
          const rawCode = String.fromCharCode(
            65 + (cp - REGIONAL_A),
            65 + (cp2 - REGIONAL_A)
          );
          const code = rawCode === "UK" ? "GB" : rawCode;
          out.push({ type: "flag", code, raw });
          i = end;
          continue;
        }
      }
    }
    buf += chars[i];
    i++;
  }
  flush();
  return out;
}

/**
 * Fast check for whether a string contains any regional indicator codepoints.
 */
export function hasRegionalFlags(text?: string | null): boolean {
  if (!text) return false;
  for (let i = 0; i < text.length; i++) {
    // Regional indicators live in surrogate pair range U+1F1E6..U+1F1FF (high surrogate 0xD83C).
    if (text.charCodeAt(i) === 0xd83c && i + 1 < text.length) {
      const low = text.charCodeAt(i + 1);
      if (low >= 0xdde6 && low <= 0xddff) return true;
    }
  }
  return false;
}
