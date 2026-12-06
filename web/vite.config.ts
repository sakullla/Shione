import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import path from "node:path";

/**
 * Injects Go html/template markers into the built dist/index.html so
 * internal/web/handler.go can toggle Telegram Mini App mode and load the
 * Telegram WebApp bridge strictly on /mini-app while standalone / stays
 * 100% offline with zero external CDN requests.
 */
function shioneGoTemplatePlugin(): Plugin {
  return {
    name: "shione-go-template",
    transformIndexHtml: {
      order: "post",
      handler(html) {
        let out = html.replace(
          /<html\b([^>]*)>/i,
          '<html lang="zh-CN" data-mini="{{.Mini}}">'
        );
        out = out.replace(
          "<!--SHIONE_MINI_APP_BRIDGE-->",
          '{{if .Mini}}<script src="https://telegram.org/js/telegram-web-app.js"></script>{{end}}'
        );
        // A Windows checkout gives web/index.html CRLF while Vite injects LF:
        // emit LF only so the committed dist is identical on every platform.
        return out.replace(/\r\n?/g, "\n");
      },
    },
  };
}

export default defineConfig({
  plugins: [react(), tailwindcss(), shioneGoTemplatePlugin()],
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "src"),
    },
  },
  build: {
    outDir: path.resolve(__dirname, "../internal/web/dist"),
    emptyOutDir: true,
    assetsDir: "assets",
    sourcemap: false,
    rollupOptions: {
      output: {
        manualChunks: {
          react: ["react", "react-dom"],
          icons: ["lucide-react"],
          i18n: [path.resolve(__dirname, "src/i18n/dict.ts")],
        },
      },
    },
  },
  server: {
    proxy: {
      "/v1": "http://127.0.0.1:8080",
      "/install": "http://127.0.0.1:8080",
      "/assets/flags.png": "http://127.0.0.1:8080",
    },
  },
});
