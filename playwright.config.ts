import { defineConfig } from "@playwright/test";
import { webUrl } from "./e2e/support/ports";

export default defineConfig({
  testDir: "./e2e",
  globalSetup: "./e2e/support/env.ts",
  workers: 1,
  use: { browserName: "chromium", baseURL: webUrl, locale: "zh-CN" },
});
