// @vitest-environment node
import { describe, expect, test } from "vitest";
import { CliRemoteLoginSchema } from "../api/schema";
import { canChangeDocVisibility, canDeleteDocResource } from "../docs/permissions";
import { DocSummarySchema } from "../docs/schema";
import { IssueSnoozeResultSchema } from "../inbox/schema";
import { cliAuthCallbackUrl, matchesSection, normalizeCliRemoteCode, parseCliAuthParams, parseCliRemoteCode, paths } from "./index";

const validState = "abcdeFGH_12345-XY";

test.each([
  ["/acme/issues", true],
  ["/acme/issues/", true],
  ["/acme/issues/ACM-1", true],
  ["/acme/issues/ACM-1/activity", true],
  ["/acme/issues-archive", false],
  ["/acme/my-issues", false],
  ["/acme/projects", false],
  ["/other/issues", false],
  ["/acme", false],
])("matchesSection handles %s", (pathname, expected) => {
  expect(matchesSection(pathname, paths.issues("acme"))).toBe(expected);
});

test("paths match the web routes", () => {
  expect(paths.login()).toBe("/login");
  expect(paths.inviteAccept("bati_a/b")).toBe("/invite/bati_a%2Fb");
  expect(paths.onboarding()).toBe("/onboarding");
  expect(paths.workspace("acme")).toBe("/acme");
  expect(paths.dashboard("acme")).toBe("/acme/dashboard");
  expect(paths.projects("acme")).toBe("/acme/projects");
  expect(paths.project("acme", "id / x")).toBe("/acme/projects/id%20%2F%20x");
  expect(paths.docs("acme")).toBe("/acme/docs");
  expect(paths.doc("acme", "doc / 1")).toBe("/acme/docs/doc%20%2F%201");
  expect(paths.settings("acme")).toBe("/acme/settings");
  expect(paths.inbox("acme")).toBe("/acme/inbox");
  expect(paths.myIssues("acme")).toBe("/acme/my-issues");
  expect(paths.settingsGeneral("acme")).toBe("/acme/settings/general");
  expect(paths.settingsMembers("acme")).toBe("/acme/settings/members");
  expect(paths.settingsLabels("acme")).toBe("/acme/settings/labels");
  expect(paths.settingsIssueTypes("acme")).toBe("/acme/settings/issue-types");
  expect(paths.settingsProfile("acme")).toBe("/acme/settings/profile");
  expect(paths.settingsTokens("acme")).toBe("/acme/settings/tokens");
  expect(paths.settingsAppearance("acme")).toBe("/acme/settings/appearance");
  expect(paths.settingsCode("acme")).toBe("/acme/settings/code");
  expect(paths.settingsNotifications("acme")).toBe("/acme/settings/notifications");
  expect(paths.settingsStatuses("acme")).toBe("/acme/settings/statuses");
  expect(paths.settingsWebhooks("acme")).toBe("/acme/settings/webhooks");
  expect(paths.settingsUsage("acme")).toBe("/acme/settings/usage");
  expect(paths.settingsWorkflows("acme")).toBe("/acme/settings/workflows");
  expect(paths.settingsWorkflow("acme", "id / x")).toBe("/acme/settings/workflows/id%20%2F%20x");
  expect(paths.settingsWorkflowNew("acme")).toBe("/acme/settings/workflows/new");
  expect(paths.settingsPlugins("acme")).toBe("/acme/settings/plugins");
  expect(paths.settingsQuickActions("acme")).toBe("/acme/settings/quick-actions");
  expect(paths.settingsAutopilots("acme")).toBe("/acme/settings/autopilots");
  expect(paths.settingsSecurity("acme")).toBe("/acme/settings/security");
  expect(paths.cliAuth()).toBe("/cli-auth");
});

test("parseCliAuthParams accepts a valid query", () => {
  expect(parseCliAuthParams(`?port=8080&state=${validState}&name=Build%20agent`)).toEqual({
    port: 8080,
    state: validState,
    name: "Build agent",
  });
  expect(parseCliAuthParams(`port=65535&state=${validState}`)).toEqual({
    port: 65535,
    state: validState,
    name: "CLI",
  });
  expect(parseCliAuthParams(`?port=1024&state=${validState}&name=${"x".repeat(70)}`)?.name).toHaveLength(60);
});

describe("parseCliAuthParams rejects bad ports", () => {
  test.each(["80", "70000", "12a4", "8080@evil.com", "", "-1", "1024.5"])("port %s", (port) => {
    expect(parseCliAuthParams(`?port=${port}&state=${validState}`)).toBeNull();
  });

  test("missing port", () => {
    expect(parseCliAuthParams(`?state=${validState}`)).toBeNull();
  });
});

describe("parseCliAuthParams rejects bad state", () => {
  test.each(["short", "aaaaaaaaaaaaaaaa/", "aaaaaaaaaaaaaaaa&", "aaaaaaaaaaaaaaaa!"])(
    "state %s",
    (state) => {
      expect(parseCliAuthParams(`?port=8080&state=${encodeURIComponent(state)}`)).toBeNull();
    },
  );

  test("missing state", () => {
    expect(parseCliAuthParams("?port=8080")).toBeNull();
  });
});

test("cliAuthCallbackUrl always targets 127.0.0.1 and encodes values", () => {
  const callback = cliAuthCallbackUrl(8080, validState, "baton token/+&", null);
  const url = new URL(callback);

  expect(callback.startsWith("http://127.0.0.1:8080/callback?")).toBe(true);
  expect(url.origin).toBe("http://127.0.0.1:8080");
  expect(url.pathname).toBe("/callback");
  expect(url.searchParams.get("state")).toBe(validState);
  expect(url.searchParams.get("token")).toBe("baton token/+&");
  expect(url.searchParams.get("expires_at")).toBe("null");
  expect(url.searchParams.get("port")).toBeNull();

  const withExpiry = new URL(cliAuthCallbackUrl(
    8080,
    validState,
    "token",
    "2026-12-31T23:59:59+08:00",
  ));
  expect(withExpiry.searchParams.get("expires_at")).toBe("2026-12-31T23:59:59+08:00");
});

test("parseCliAuthParams defaults an empty name to CLI", () => {
  expect(parseCliAuthParams(`?port=8080&state=${validState}&name=`)?.name).toBe("CLI");
});

test.each(["8080@evil.com" as unknown as number, 80, 70000, 8080.5])(
  "cliAuthCallbackUrl rejects port %s",
  (port) => {
    expect(() => cliAuthCallbackUrl(port, validState, "token", null)).toThrow(RangeError);
  },
);

test.each(["short", "aaaaaaaaaaaaaaaa/", "a".repeat(129)])(
  "cliAuthCallbackUrl rejects state %s",
  (state) => {
    expect(() => cliAuthCallbackUrl(8080, state, "token", null)).toThrow(RangeError);
  },
);

test("issue collection and detail paths match the workspace slug and encode the identifier", () => {
  expect(paths.issues("acme")).toBe("/acme/issues");
  expect(paths.issue("acme", "ACM-1 / x")).toBe("/acme/issues/ACM-1%20%2F%20x");
});

test("squad and chat paths match the workspace slug and encode IDs", () => {
  expect(paths.squads("acme")).toBe("/acme/squads");
  expect(paths.squad("acme", "sq/1")).toBe("/acme/squads/sq%2F1");
  expect(paths.chats("acme")).toBe("/acme/chats");
  expect(paths.chat("acme", "ch #1")).toBe("/acme/chats/ch%20%231");
  expect(paths.chat("acme", "ch #1", { runId: null })).toBe("/acme/chats/ch%20%231");
  expect(paths.chat("acme", "ch #1", { runId: "" })).toBe("/acme/chats/ch%20%231");
  expect(paths.chat("acme", "ch #1", { runId: "run/42" })).toBe("/acme/chats/ch%20%231?run=run%2F42");
});

test("runCompare builds the compare path with optional left and right query parameters", () => {
  expect(paths.runCompare("acme")).toBe("/acme/runs/compare");
  expect(paths.runCompare("acme", "run-1")).toBe("/acme/runs/compare?left=run-1");
  expect(paths.runCompare("acme", undefined, "run-2")).toBe("/acme/runs/compare?right=run-2");
  expect(paths.runCompare("acme", "run-1", "run-2")).toBe("/acme/runs/compare?left=run-1&right=run-2");
  expect(paths.runCompare("acme", "r/1", "r#2")).toBe("/acme/runs/compare?left=r%2F1&right=r%232");
});

test("parseCliRemoteCode normalizes unambiguous base32 codes and is mutually exclusive with local callback params", () => {
  expect(normalizeCliRemoteCode("abcd efgh-jklm-npqr")).toBe("ABCD-EFGH-JKLM-NPQR");
  expect(normalizeCliRemoteCode("ABCD-EFGH-JKLM-01IO")).toBeNull();
  expect(parseCliRemoteCode("?remote=abcd-efgh-jklm-npqr")).toBe("ABCD-EFGH-JKLM-NPQR");
  expect(parseCliRemoteCode(`?remote=ABCD-EFGH-JKLM-NPQR&port=8080&state=${validState}`)).toBeNull();
  expect(parseCliAuthParams(`?port=8080&state=${validState}&remote=ABCD-EFGH-JKLM-NPQR`)).toBeNull();
});

test("Tier-1 Zod schemas handle missing and unknown server fields gracefully", () => {
  const remote = CliRemoteLoginSchema.parse({
    device_name: "  ",
    status: "future_status",
    expires_at: "2026-12-31T00:00:00Z",
  });
  expect(remote).toEqual({
    deviceName: "CLI",
    status: "unknown",
    expiresAt: "2026-12-31T00:00:00Z",
  });

  const baseDocWire = {
    id: "d1",
    workspace_id: "ws1",
    title: "Note",
    revision: 1,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  };
  expect(DocSummarySchema.parse(baseDocWire).visibility).toBe("workspace");
  expect(DocSummarySchema.parse({ ...baseDocWire, visibility: "unexpected" }).visibility).toBe("workspace");
  expect(DocSummarySchema.parse({ ...baseDocWire, visibility: "private" }).visibility).toBe("private");

  expect(canDeleteDocResource({ createdByType: "member", createdById: "alice", visibility: "private" }, "owner-id", "owner", [])).toBe(false);
  expect(canDeleteDocResource({ createdByType: "member", createdById: "alice", visibility: "private" }, "alice", "member", [])).toBe(true);
  expect(canChangeDocVisibility({ createdByType: "member", createdById: "alice" }, "alice", "member")).toBe(true);
  expect(canChangeDocVisibility({ createdByType: "member", createdById: "alice" }, "alice", "guest")).toBe(false);
  expect(canChangeDocVisibility({ createdByType: "member", createdById: "alice" }, "owner-id", "owner")).toBe(false);

  expect(IssueSnoozeResultSchema.parse({ issue_id: "iss-1", snoozed_until: null })).toEqual({
    issueId: "iss-1",
    snoozedUntil: null,
    changed: 0,
  });
});
