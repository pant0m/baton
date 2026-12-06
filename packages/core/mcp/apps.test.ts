import { expect, test } from "vitest";
import { AppsSchema } from "./apps";

test("unknown account policies fail closed and credentials stay outside the view", () => {
  const app = { id: "app", name: "Remote", transport: "http", description: "", assigned_agent_count: 0,
    created_at: "2026-12-05T00:00:00Z", updated_at: "2026-12-05T00:00:00Z",
    personal_needs_reconnect: true, agents: [{ id: "agent", name: "Agent", account_scope: "future" }],
    allowed_accounts: "future", oauth_status: "future", access_token: "redacted-fixture", personal_token: "redacted-fixture" };
  const result = AppsSchema.parse({ apps: [app], catalog: [] }).apps[0];
  expect(result?.allowedAccounts).toBe("unknown");
  expect(result?.agents[0]?.accountScope).toBe("unknown");
  expect(result?.personalNeedsReconnect).toBe(true);
  expect(result?.personalConnected).toBe(false);
  expect(JSON.stringify(result)).not.toContain("redacted-fixture");
  expect(() => AppsSchema.parse({ apps: [{ ...app, personal_connected: "yes" }], catalog: [] })).toThrow();
});
