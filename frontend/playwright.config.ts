import { defineConfig, devices } from "@playwright/test";

// Runs against `vite preview` of a mock-mode build (VITE_MOCK_API=1): no backend needed.
export default defineConfig({
  testDir: "tests",
  outputDir: "tests/.output",
  fullyParallel: true,
  reporter: [["list"]],
  use: { baseURL: "http://localhost:4173" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: {
    command:
      "VITE_MOCK_API=1 npm run build && npx vite preview --port 4173 --strictPort",
    url: "http://localhost:4173",
    reuseExistingServer: !process.env.CI,
    timeout: 120_000,
  },
});
