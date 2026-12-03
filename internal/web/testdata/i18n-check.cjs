// Lists every Chinese source string passed to t() / data-i18n and reports the
// ones missing an English entry in assets/i18n.js. Usage:
//   node testdata/i18n-check.cjs          -> missing keys, exit 1 if any
//   node testdata/i18n-check.cjs --all    -> every key
const fs = require("node:fs");
const path = require("node:path");
const dir = path.join(__dirname, "..");
const keys = new Set();
const add = (s) => s && /[\u4e00-\u9fff]/.test(s) && keys.add(s);
for (const f of ["app.js", "ui.js", "reports.js", "wizard.js", "settings.js", "setup.js"]) {
  const src = fs.readFileSync(path.join(dir, "assets", f), "utf8");
  for (const m of src.matchAll(/\bt\(\s*"((?:[^"\\]|\\.)*)"/g)) add(m[1]);
  // Lookup tables whose values are translated at use (states, categories, audit actions).
  for (const m of src.matchAll(/^\s+"?[\w.]+"?: "([^"]+)",?$/gm)) add(m[1]);
}
const html = fs.readFileSync(path.join(dir, "index.html"), "utf8");
for (const m of html.matchAll(/data-i18n(?:-label)?="([^"]+)"/g)) add(m[1]);
const dict = fs.readFileSync(path.join(dir, "assets", "i18n.js"), "utf8");
const known = new Set(
  [...dict.matchAll(/^\s*"((?:[^"\\]|\\.)*)":/gm)].map((m) => m[1]),
);
const all = process.argv.includes("--all");
const missing = [...keys].filter((k) => all || !known.has(k));
console.log(missing.join("\n"));
console.error((all ? "keys: " : "missing: ") + missing.length + " / " + keys.size);
if (!all && missing.length) process.exitCode = 1;
