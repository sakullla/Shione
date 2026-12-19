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
  root.classList.toggle("dark", dark);

  var hex = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i;
  // Host colors may change at runtime. Check every text/background pairing
  // before overriding the offline palette, including the button hover state.
  function luminance(color) {
    var digits = color.slice(1);
    if (digits.length === 3) digits = digits.replace(/./g, "$&$&");
    var channels = digits.match(/../g).map(function (byte) {
      var value = parseInt(byte, 16) / 255;
      return value <= 0.04045 ? value / 12.92 : Math.pow((value + 0.055) / 1.055, 2.4);
    });
    return 0.2126 * channels[0] + 0.7152 * channels[1] + 0.0722 * channels[2];
  }
  function readable(ink, bg) {
    if (!ink || !bg) return false;
    var a = luminance(ink), b = luminance(bg);
    return (Math.max(a,b) + 0.05) / (Math.min(a,b) + 0.05) >= 4.5;
  }
  var tgKeys = ["--bg", "--surface", "--glass", "--ink", "--ink-2", "--muted",
    "--brand", "--brand-hover", "--brand-ink", "--brand-on"];
  window.__applyTelegramTheme = function (useNative) {
    for (var i = 0; i < tgKeys.length; i++) root.style.removeProperty(tgKeys[i]);
    delete root.dataset.tgTheme;
    var tp = useNative && tg && tg.themeParams;
    if (!tp || typeof tp !== "object") return null;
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
    var brand = pick(tp.button_color, tp.accent_text_color);
    var accentText = pick(tp.accent_text_color, tp.link_color, brand);
    var btnText = pick(tp.button_text_color) || "#ffffff";
    var isDark = root.dataset.theme === "dark";
    var backgrounds = [bg, surface, isDark ? "#151f36" : "#e9effa", isDark ? "#1e2c4a" : "#dce5f5"];
    var across = function (color) {
      return backgrounds.every(function (base) { return readable(color, base); });
    };
    // Preserve contrast for status colors and floating surfaces in the same scheme.
    var statusColors = isDark ? ["#34d399", "#fbbf24", "#ff91a5", "#80b8ff"] : ["#107256", "#985607", "#bf2044", "#2563eb"];
    if (!across(ink) || !statusColors.every(function (color) {
      return readable(color, bg) && readable(color, surface);
    })) return null;
    if (!across(muted)) muted = ink;
    if (!across(brand) || !readable(btnText, brand)) {
      brand = isDark ? "#38d6ff" : "#03639b";
      btnText = isDark ? "#041224" : "#ffffff";
    }
    if (!across(brand)) return null;
    root.dataset.tgTheme = "1";
    root.style.setProperty("--bg", bg);
    root.style.setProperty("--surface", surface);
    root.style.setProperty("--glass", surface);
    root.style.setProperty("--ink", ink);
    root.style.setProperty("--ink-2", ink);
    root.style.setProperty("--muted", muted);
    root.style.setProperty("--brand", brand);
    root.style.setProperty("--brand-hover", brand);
    root.style.setProperty("--brand-ink", across(accentText) ? accentText : brand);
    root.style.setProperty("--brand-on", btnText);
    return {
      bg: bg || surface,
      header: pick(tp.header_bg_color, surface, bg),
      bottom: pick(tp.bottom_bar_bg_color, surface, bg),
      button: brand,
      buttonText: btnText,
    };
  };

  var applied = tg && !store.theme ? window.__applyTelegramTheme(true) : null;
  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.content =
      (applied && applied.bg) || (dark ? "#070b16" : "#f1f5fc");
  }

  var user = tg && tg.initDataUnsafe && tg.initDataUnsafe.user,
    wanted =
      store.lang ||
      (user && user.language_code) ||
      (navigator.languages && navigator.languages[0]) ||
      navigator.language ||
      "zh";
  root.lang = /^zh/i.test(wanted) ? "zh-CN" : "en";
})();
