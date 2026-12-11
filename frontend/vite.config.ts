import { sveltekit } from "@sveltejs/kit/vite";
import { svelteTesting } from "@testing-library/svelte/vite";
import { loadEnv } from "vite";
import { defineConfig } from "vitest/config";

// BACKEND_URL points the dev/preview proxy at the Go backend.
export default defineConfig(({ mode }) => {
  const target = loadEnv(mode, ".", "").BACKEND_URL || "http://localhost:8080";
  const proxy = { "/api": target, "/branding": target };
  return {
    plugins: [sveltekit(), svelteTesting()],
    server: { proxy },
    preview: { proxy },
    test: { include: ["src/**/*.test.ts"], environment: "jsdom" },
  };
});
