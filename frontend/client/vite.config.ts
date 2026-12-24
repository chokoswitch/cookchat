import { paraglideVitePlugin } from "@inlang/paraglide-js";
import tailwindcss from "@tailwindcss/vite";
import { tanstackStart } from "@tanstack/react-start/plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  optimizeDeps: {
    // TanStack's store imports this CommonJS shim. Include it directly so
    // conversion to ESM does not depend on where the store is hoisted.
    include: ["use-sync-external-store/shim/with-selector"],
  },
  plugins: [
    paraglideVitePlugin({
      project: "./project.inlang",
      outdir: "./src/paraglide",
      strategy: ["url", "baseLocale"],
      trailingSlash: "never",
    }),
    tanstackStart({
      prerender: {
        enabled: true,
        // TanStack already discovers all unprefixed static routes.
        crawlLinks: false,
      },
      pages: [
        // Crawl English navigation and seed pages without incoming links.
        { path: "/en", prerender: { crawlLinks: true } },
        { path: "/en/login" },
        { path: "/en/custom" },
        { path: "/en/recipes/add" },
        // TanStack's spa option only emits the default locale's fallback.
        {
          path: "/en/_shell",
          prerender: {
            headers: { "X-TSS_SHELL": "true" },
            autoSubfolderIndex: false,
          },
        },
      ],
      spa: {
        maskPath: "/_shell",
        prerender: {
          enabled: true,
        },
      },
    }),
    react({}),
    tailwindcss(),
  ],
  server: {
    port: process.env.PORT ? Number.parseInt(process.env.PORT, 10) : 8080,
    proxy: {
      "/frontendapi.FrontendService": {
        target: process.env.SERVICE_FRONTEND ?? "https://alpha.coopii.app",
        changeOrigin: true,
      },
    },
  },
});
