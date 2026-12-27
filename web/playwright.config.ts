import { defineConfig } from "@playwright/test";

const baseURL = `https://127.0.0.1:${process.env.E2E_PORT ?? "38764"}`;
export default defineConfig({
  testDir: "e2e",
  workers: 1,
  timeout: 45000,
  use: { baseURL, ignoreHTTPSErrors: true, trace: "retain-on-failure" },
  webServer: {
    ignoreHTTPSErrors: true,
    command: "bash scripts/test-server.sh",
    url: `${baseURL}/health/db`,
    timeout: 120000,
  },
  projects: ["chromium", "firefox", "webkit"].map((name) => ({
    name,
    use: { browserName: name as "chromium" | "firefox" | "webkit" },
  })),
});
