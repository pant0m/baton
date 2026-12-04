import { defineConfig } from "@playwright/test";
import { webUrl } from "./e2e/support/ports";

export default defineConfig({
  testDir: "./e2e",
  globalSetup: "./e2e/support/env.ts",
  workers: 1,
  // A bounded action timeout makes a stuck click or fill fail at its own line with Playwright's
  // actionability log, instead of surfacing only as the whole test's timeout.
  use: { browserName: "chromium", baseURL: webUrl, locale: "zh-CN", actionTimeout: 30_000 },
});
