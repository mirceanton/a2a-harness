import { svelteTesting } from "@testing-library/svelte/vite";
import { withPwa } from "@vite-pwa/sveltekit";
import { loadEnv } from "vite";
import { defineConfig } from "vitest/config";
import svelteConfig from "./svelte.config.js";

// BACKEND_URL points the dev/preview proxy at the Go backend.
export default defineConfig(({ mode }) => {
  const target = loadEnv(mode, ".", "").BACKEND_URL || "http://localhost:8080";
  const proxy = { "/api": target };
  return {
    plugins: [
      withPwa(
        { preprocess: svelteConfig.preprocess, ...svelteConfig.kit },
        {
          manifest: false, // Runtime branding is served by the backend.
          injectRegister: false,
          strategies: "buildSW",
          filename: "sw.js",
          buildSW: {
            swSrc: "src/pwa-worker.ts",
            globPatterns: ["client/_app/immutable/**/*.{js,css}"],
            modifyURLPrefix: {}, // Use exactly these globs plus the SPA fallback.
          },
          kit: { adapterFallback: "index.html", spa: { fallbackMapping: "/" } },
        },
      ),
      svelteTesting(),
    ],
    server: { proxy },
    preview: { proxy },
    test: { include: ["src/**/*.test.ts"], environment: "jsdom" },
  };
});
