import { availableParallelism } from "node:os";
import { defineConfig } from "@playwright/test";
import { webUrl } from "./e2e/support/ports";

function workerCount(): number {
  const raw = process.env.BATON_E2E_WORKERS;
  if (raw) {
    const parsed = Number(raw);
    if (Number.isInteger(parsed) && parsed >= 1) return parsed;
  }
  return Math.max(2, Math.min(4, Math.floor(availableParallelism() / 2)));
}

// These specs stop/restart the shared server or toggle the collab sidecar, so they
// must run one at a time after the parallel suite completes.
const serialSpecs = [
  "realtime.spec.ts",
  "document-live.spec.ts",
  "issue-live-description.spec.ts",
] as const;

// When a developer filters to specific spec files on the CLI, omit project
// dependencies so running a single serial spec does not trigger the entire suite.
const hasExplicitSpecFilter = process.argv
  .slice(2)
  .some(arg => !arg.startsWith("-") && (arg.includes(".spec.") || arg.startsWith("e2e/")));

export default defineConfig({
  testDir: "./e2e",
  globalSetup: "./e2e/support/env.ts",
  workers: workerCount(),
  projects: [
    {
      name: "parallel",
      testIgnore: [...serialSpecs],
    },
    {
      name: "serial-realtime",
      testMatch: "realtime.spec.ts",
      ...(hasExplicitSpecFilter ? {} : { dependencies: ["parallel"] }),
    },
    {
      name: "serial-doc-live",
      testMatch: "document-live.spec.ts",
      ...(hasExplicitSpecFilter ? {} : { dependencies: ["serial-realtime"] }),
    },
    {
      name: "serial-issue-live",
      testMatch: "issue-live-description.spec.ts",
      ...(hasExplicitSpecFilter ? {} : { dependencies: ["serial-doc-live"] }),
    },
  ],
  // A bounded action timeout makes a stuck click or fill fail at its own line with Playwright's
  // actionability log, instead of surfacing only as the whole test's timeout.
  use: { browserName: "chromium", baseURL: webUrl, locale: "zh-CN", actionTimeout: 30_000 },
});
