import { defineConfig, devices } from "@playwright/test";

const pushFixture = Boolean(process.env.HARNESS_TEST_DATABASE_URL);

// The mock-mode build needs no backend except for the push action integration test.
export default defineConfig({
  testDir: "tests",
  outputDir: "tests/.output",
  fullyParallel: true,
  metadata: { pushFixture },
  reporter: [["list"]],
  use: { baseURL: "http://localhost:4173" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: [
    {
      command:
        "VITE_MOCK_API=1 npm run build && npx vite preview --port 4173 --strictPort",
      env: pushFixture ? { BACKEND_URL: "http://127.0.0.1:4174" } : {},
      url: "http://localhost:4173",
      reuseExistingServer: !process.env.CI && !pushFixture,
      timeout: 120_000,
    },
    ...(pushFixture
      ? [
          {
            command:
              "cd ../backend && go test -count=1 -run '^TestPushBrowserFixture$' ./internal/auth",
            env: { HARNESS_PUSH_BROWSER_FIXTURE: "1" },
            url: "http://127.0.0.1:4174/healthz",
            timeout: 120_000,
            gracefulShutdown: { signal: "SIGTERM" as const, timeout: 5000 },
          },
        ]
      : []),
  ],
});
