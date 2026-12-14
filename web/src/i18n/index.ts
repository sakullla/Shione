import { EN_DICT } from "./dict.ts";

export type Lang = "zh" | "en";

export function detectLang(): Lang {
  if (typeof document !== "undefined") {
    return document.documentElement.lang.toLowerCase().startsWith("en")
      ? "en"
      : "zh";
  }
  return "zh";
}

let currentLang: Lang = detectLang();

export function getLang(): Lang {
  return currentLang;
}

export function getLocale(): string {
  return currentLang === "en" ? "en-US" : "zh-CN";
}

export function setLang(next: Lang): void {
  currentLang = next;
  if (typeof document !== "undefined") {
    document.documentElement.lang = next === "en" ? "en" : "zh-CN";
  }
  try {
    localStorage.setItem("tide-lang", next === "en" ? "en" : "zh-CN");
  } catch {
    // ignore storage errors
  }
}

export function hasTranslation(key: string): boolean {
  return Object.prototype.hasOwnProperty.call(EN_DICT, key);
}

export function t(key: string, ...args: (string | number)[]): string {
  const template = currentLang === "en" ? EN_DICT[key] || key : key;
  if (!args.length) return template;
  return template.replace(/\{(\d+)\}/g, (_, idx) => {
    const val = args[Number(idx)];
    return val === undefined ? "" : String(val);
  });
}
