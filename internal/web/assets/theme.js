// Runs before first paint: picks colour scheme and language so the page never
// flashes the wrong theme. Preference order: saved choice, Telegram, browser.
(function () {
  var root = document.documentElement,
    tg = window.Telegram && window.Telegram.WebApp,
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
  var user = tg && tg.initDataUnsafe && tg.initDataUnsafe.user,
    wanted =
      store.lang ||
      (user && user.language_code) ||
      (navigator.languages && navigator.languages[0]) ||
      navigator.language ||
      "zh";
  root.lang = /^zh/i.test(wanted) ? "zh-CN" : "en";
})();
