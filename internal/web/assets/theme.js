// Runs before first paint: picks colour scheme, Telegram Mini App themeParams
// and language so the page never flashes the wrong theme or surface colours.
(function () {
  var root = document.documentElement,
    mini = root.dataset.mini === "true",
    tg = mini && window.Telegram && window.Telegram.WebApp,
    store = {};
  try {
    store.theme = localStorage.getItem("tide-theme");
    store.lang = localStorage.getItem("tide-lang");
  } catch (e) {}
  var dark =
    store.theme === "dark" ||
    (!store.theme &&
      (tg && tg.colorScheme
        ? tg.colorScheme === "dark"
        : window.matchMedia &&
          matchMedia("(prefers-color-scheme: dark)").matches));
  root.dataset.theme = dark ? "dark" : "light";

  var hex = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i;
  var tgKeys = [
    "--bg",
    "--bg-tint",
    "--surface",
    "--surface-2",
    "--surface-3",
    "--glass",
    "--line",
    "--line-strong",
    "--ink",
    "--ink-2",
    "--muted",
    "--brand",
    "--brand-hover",
    "--brand-soft",
    "--brand-line",
    "--brand-ink",
    "--ring",
    "--grad",
  ];
  window.__applyTelegramTheme = function (useNative) {
    var tp = useNative && tg && tg.themeParams;
    if (!tp || typeof tp !== "object") {
      for (var i = 0; i < tgKeys.length; i++) root.style.removeProperty(tgKeys[i]);
      delete root.dataset.tgTheme;
      return null;
    }
    var pick = function () {
      for (var i = 0; i < arguments.length; i++) {
        if (typeof arguments[i] === "string" && hex.test(arguments[i]))
          return arguments[i];
      }
      return "";
    };
    var bg = pick(tp.secondary_bg_color, tp.bg_color);
    var surface = pick(tp.section_bg_color, tp.bg_color);
    var ink = pick(tp.text_color);
    var muted = pick(tp.hint_color, tp.subtitle_text_color);
    var sep = pick(tp.section_separator_color);
    var brand = pick(tp.button_color, tp.accent_text_color);
    var accentText = pick(tp.accent_text_color, tp.link_color, brand);
    var btnText = pick(tp.button_text_color) || "#ffffff";
    if (!bg && !surface && !brand) return null;

    root.dataset.tgTheme = "1";
    if (bg) root.style.setProperty("--bg", bg);
    if (surface) {
      root.style.setProperty("--surface", surface);
      root.style.setProperty("--surface-2", "color-mix(in srgb, " + surface + " 92%, var(--ink))");
      root.style.setProperty("--surface-3", "color-mix(in srgb, " + surface + " 84%, var(--ink))");
      root.style.setProperty("--glass", "color-mix(in srgb, " + surface + " 86%, transparent)");
    }
    if (ink) {
      root.style.setProperty("--ink", ink);
      root.style.setProperty("--ink-2", "color-mix(in srgb, " + ink + " 78%, var(--bg))");
    }
    if (muted) root.style.setProperty("--muted", muted);
    if (sep) {
      root.style.setProperty("--line", sep);
      root.style.setProperty("--line-strong", "color-mix(in srgb, " + sep + " 70%, var(--ink))");
    } else if (ink) {
      root.style.setProperty("--line", "color-mix(in srgb, " + ink + " 11%, transparent)");
      root.style.setProperty("--line-strong", "color-mix(in srgb, " + ink + " 20%, transparent)");
    }
    if (brand) {
      root.style.setProperty("--brand", brand);
      root.style.setProperty("--brand-hover", "color-mix(in srgb, " + brand + " 88%, var(--ink))");
      root.style.setProperty("--brand-soft", "color-mix(in srgb, " + brand + " 14%, transparent)");
      root.style.setProperty("--brand-line", "color-mix(in srgb, " + brand + " 42%, transparent)");
      root.style.setProperty("--brand-ink", accentText || brand);
      root.style.setProperty("--ring", "color-mix(in srgb, " + brand + " 30%, transparent)");
      root.style.setProperty(
        "--grad",
        "linear-gradient(135deg, " + brand + " 0%, color-mix(in srgb, " + brand + " 68%, #06b6d4) 100%)",
      );
      root.style.setProperty(
        "--bg-tint",
        "radial-gradient(960px 420px at 100% -10%, color-mix(in srgb, " +
          brand +
          " 14%, transparent) 0%, transparent 62%)",
      );
    }
    return {
      bg: bg || surface,
      header: pick(tp.header_bg_color, surface, bg),
      bottom: pick(tp.bottom_bar_bg_color, surface, bg),
      button: brand,
      buttonText: btnText,
    };
  };

  if (tg && !store.theme) window.__applyTelegramTheme(true);

  var user = tg && tg.initDataUnsafe && tg.initDataUnsafe.user,
    wanted =
      store.lang ||
      (user && user.language_code) ||
      (navigator.languages && navigator.languages[0]) ||
      navigator.language ||
      "zh";
  root.lang = /^zh/i.test(wanted) ? "zh-CN" : "en";
})();
