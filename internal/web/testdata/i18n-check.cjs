// Lists every Chinese source string passed to t() in web/src and reports any
// missing English entry in web/src/i18n/dict.ts. Usage:
//   node internal/web/testdata/i18n-check.cjs          -> missing keys, exit 1 if any
//   node internal/web/testdata/i18n-check.cjs --all    -> every key
const fs = require("node:fs");
const path = require("node:path");
const srcRoot = path.join(__dirname, "..", "..", "..", "web", "src");
const keys = new Set();
const add = (s) => s && /[\u4e00-\u9fff]/.test(s) && keys.add(s);

function walk(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(full);
    else if (/\.(ts|tsx)$/.test(entry.name) && entry.name !== "dict.ts") {
      const src = fs.readFileSync(full, "utf8");
      for (const m of src.matchAll(/\bt\(\s*"((?:[^"\\]|\\.)*)"/g)) {
        try {
          add(JSON.parse('"' + m[1] + '"'));
        } catch {
          add(m[1]);
        }
      }
    }
  }
}

walk(srcRoot);
const dict = fs.readFileSync(path.join(srcRoot, "i18n", "dict.ts"), "utf8");
const known = new Set(
  [...dict.matchAll(/^\s*"((?:[^"\\]|\\.)*)":/gm)].map((m) => {
    try {
      return JSON.parse('"' + m[1] + '"');
    } catch {
      return m[1];
    }
  })
);
const all = process.argv.includes("--all");
const missing = [...keys].filter((k) => all || !known.has(k));
if (missing.length) console.log(missing.join("\n"));
console.error((all ? "keys: " : "missing: ") + missing.length + " / " + keys.size);
if (!all && missing.length) process.exitCode = 1;
