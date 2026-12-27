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
  function parseHex(color) {
    var digits = color.slice(1);
    if (digits.length === 3) digits = digits.replace(/./g, "$&$&");
    return [
      parseInt(digits.slice(0, 2), 16),
      parseInt(digits.slice(2, 4), 16),
      parseInt(digits.slice(4, 6), 16),
    ];
  }
  function toHex(rgb) {
    return (
      "#" +
      rgb
        .map(function (c) {
          var v = Math.max(0, Math.min(255, Math.round(c)));
          return (v < 16 ? "0" : "") + v.toString(16);
        })
        .join("")
    );
  }
  function mixHex(fg, bg, weight) {
    var a = parseHex(fg),
      b = parseHex(bg),
      w = Math.max(0, Math.min(1, weight));
    return toHex([
      a[0] * w + b[0] * (1 - w),
      a[1] * w + b[1] * (1 - w),
      a[2] * w + b[2] * (1 - w),
    ]);
  }
  function rgba(color, alpha) {
    var rgb = parseHex(color);
    return "rgba(" + rgb[0] + ", " + rgb[1] + ", " + rgb[2] + ", " + alpha + ")";
  }
  // Host colors may change at runtime. Check every text/background pairing
  // before overriding the offline palette, including derived neutral surfaces.
  function luminance(color) {
    var channels = parseHex(color).map(function (byte) {
      var value = byte / 255;
      return value <= 0.04045 ? value / 12.92 : Math.pow((value + 0.055) / 1.055, 2.4);
    });
    return 0.2126 * channels[0] + 0.7152 * channels[1] + 0.0722 * channels[2];
  }
  function readable(ink, bg) {
    if (!ink || !bg) return false;
    var a = luminance(ink),
      b = luminance(bg);
    return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05) >= 4.5;
  }

  var tgKeys = [
    "--bg",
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
    "--brand-on",
    "--ring",
  ];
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

    if (!bg || !surface || !ink) return null;

    var surface2 = mixHex(ink, surface, isDark ? 0.06 : 0.05);
    var surface3 = mixHex(ink, surface, isDark ? 0.12 : 0.10);
    var backgrounds = [bg, surface, surface2, surface3];
    var across = function (color) {
      return backgrounds.every(function (base) {
        return readable(color, base);
      });
    };
    // Preserve contrast for status colors and floating surfaces in the same scheme.
    var statusColors = isDark
      ? ["#34d399", "#fbbf24", "#fb7185", "#60a5fa"]
      : ["#0f7657", "#9a5508", "#be1f42", "#1d4ed8"];
    if (
      !across(ink) ||
      !statusColors.every(function (color) {
        return readable(color, bg) && readable(color, surface);
      })
    ) {
      return null;
    }

    // Telegram's stock hint gray is often below 4.5:1. Darken it only as far as
    // needed: falling back to ink makes placeholders look like typed text.
    if (!across(muted)) {
      var hint = muted || surface;
      muted = ink;
      for (var step = 1; step < 20; step++) {
        var candidate = mixHex(ink, hint, step / 20);
        if (across(candidate)) {
          muted = candidate;
          break;
        }
      }
    }
    var ink2Candidate = mixHex(surface, ink, 0.18);
    var ink2 = across(ink2Candidate) ? ink2Candidate : ink;

    var fallbackBrand = isDark ? "#38bdf8" : "#2563eb";
    var fallbackBrandInk = isDark ? "#7dd3fc" : "#1d4ed8";
    var fallbackBtnText = isDark ? "#06131f" : "#ffffff";
    var onPrimarySurfaces = function (color) {
      return readable(color, bg) && readable(color, surface);
    };

    if (!onPrimarySurfaces(brand) || !readable(btnText, brand)) {
      brand = fallbackBrand;
      btnText = fallbackBtnText;
    }
    if (!onPrimarySurfaces(brand) || !readable(btnText, brand)) return null;

    var brandInk = across(accentText)
      ? accentText
      : across(brand)
        ? brand
        : across(fallbackBrandInk)
          ? fallbackBrandInk
          : "";
    if (!brandInk) return null;

    var brandHoverCandidate = mixHex(isDark ? "#ffffff" : "#000000", brand, 0.14);
    var brandHover = readable(btnText, brandHoverCandidate)
      ? brandHoverCandidate
      : brand;
    var line = rgba(ink, isDark ? 0.1 : 0.09);
    var lineStrong = rgba(ink, isDark ? 0.18 : 0.16);
    var brandSoft = rgba(brand, isDark ? 0.14 : 0.1);
    var brandLine = rgba(brand, isDark ? 0.3 : 0.26);
    var ring = rgba(brand, isDark ? 0.28 : 0.22);

    root.dataset.tgTheme = "1";
    root.style.setProperty("--bg", bg);
    root.style.setProperty("--surface", surface);
    root.style.setProperty("--surface-2", surface2);
    root.style.setProperty("--surface-3", surface3);
    root.style.setProperty("--glass", surface);
    root.style.setProperty("--line", line);
    root.style.setProperty("--line-strong", lineStrong);
    root.style.setProperty("--ink", ink);
    root.style.setProperty("--ink-2", ink2);
    root.style.setProperty("--muted", muted);
    root.style.setProperty("--brand", brand);
    root.style.setProperty("--brand-hover", brandHover);
    root.style.setProperty("--brand-soft", brandSoft);
    root.style.setProperty("--brand-line", brandLine);
    root.style.setProperty("--brand-ink", brandInk);
    root.style.setProperty("--brand-on", btnText);
    root.style.setProperty("--ring", ring);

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
      (applied && applied.bg) || (dark ? "#0b0d11" : "#f8f9fb");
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
