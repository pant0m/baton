import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import { createApiClient, departureImpactQueryOptions, memberOverviewQueryOptions, MemberOverviewSchema, membersQueryOptions } from "../index";

const rows = [
  { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
  { user_id: "bob", name: "Bob", email: "bob@example.test", role: "future-role" },
];

function fakeApi(truncated = false) {
  const fetch = vi.fn<typeof globalThis.fetch>(async () => Response.json({ members: rows }, { headers: truncated ? { "X-Baton-Truncated": "true" } : {} }));
  return { fetch, api: createApiClient({ baseUrl: "https://baton.test", getWorkspaceId: () => "ws1", fetch }) };
}

test.each([true, false])("listMembers parses members and truncation (%s)", async truncated => {
  const { api, fetch } = fakeApi(truncated);
  await expect(api.listMembers()).resolves.toEqual({ members: [
    { userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner" },
    { userId: "bob", name: "Bob", email: "bob@example.test", avatar: "", role: "member" },
  ], truncated });
  expect(fetch).toHaveBeenCalledWith("https://baton.test/api/members", expect.objectContaining({ method: "GET" }));
  expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-Workspace-ID")).toBe("ws1");
});

test("departure preview scopes the member and workspace and rejects invalid counts", async () => {
  const counts = { autopilots: 1, workflows: 2, pending_reviews: 3, squads: 4, private_agents: 5, runtimes: 6, workspace_agents: 7 };
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(Response.json(counts))
    .mockResolvedValueOnce(Response.json({ ...counts, cancelled_runs: -1 }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const options = departureImpactQueryOptions(api, "ws1", "a/b");
  await expect(new QueryClient().fetchQuery(options)).resolves.toEqual({
    autopilots: 1, workflows: 2, pendingReviews: 3, squads: 4, privateAgents: 5, runtimes: 6, workspaceAgents: 7,
    cancelledRuns: 0, privateViews: 0, sharedViews: 0, privateQuickActions: 0, appConnections: 0,
  });
  expect(options.queryKey).not.toEqual(departureImpactQueryOptions(api, "ws2", "a/b").queryKey);
  expect(fetch.mock.calls[0]?.[0]).toBe("https://baton.test/api/members/a%2Fb/departure-impact");
  expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-Workspace-ID")).toBe("ws1");
  await expect(api.getDepartureImpact("a/b")).rejects.toMatchObject({ code: "invalid_response" });
});

test("members query scopes cache entries to the workspace", async () => {
  const { api, fetch } = fakeApi();
  const client = new QueryClient();
  const options = membersQueryOptions(api, "ws1");
  expect(options.queryKey).toEqual(["ws", "ws1", "members"]);
  const result = await client.fetchQuery(options);
  expect(client.getQueryData(options.queryKey)).toEqual(result);
  expect(client.getQueryData(membersQueryOptions(api, "ws2").queryKey)).toBeUndefined();
  expect(fetch).toHaveBeenCalledTimes(1);
  client.clear();
});

test("member overview parses live work and scopes its request and cache to the selected member", async () => {
  const issue = { id: "issue-1", identifier: "TEAM-1", title: "Review" };
  const agent = { id: "agent-1", name: "Reviewer", online: true, active_run_count: 2 };
  const payload = { member: rows[1], issues: [issue], agents: [agent] };
  const fetch = vi.fn<typeof globalThis.fetch>(async () => Response.json(payload));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const options = memberOverviewQueryOptions(api, "ws1", "bob");
  const client = new QueryClient();
  const overview = await client.fetchQuery(options);
  expect(overview.member).toMatchObject({ userId: "bob", role: "member" });
  expect(overview.issues).toEqual([issue]);
  expect(overview.agents).toEqual([{ id: "agent-1", name: "Reviewer", avatar: "", online: true, activeRunCount: 2 }]);
  expect(fetch.mock.calls[0]?.[0]).toBe("https://baton.test/api/members/bob/overview");
  expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-Workspace-ID")).toBe("ws1");
  expect(client.getQueryData(memberOverviewQueryOptions(api, "ws2", "bob").queryKey)).toBeUndefined();
  expect(client.getQueryData(memberOverviewQueryOptions(api, "ws1", "alice").queryKey)).toBeUndefined();
  expect(MemberOverviewSchema.parse({ member: rows[1] })).toMatchObject({ issues: [], agents: [] });
  expect(MemberOverviewSchema.safeParse({ ...payload, agents: [{ ...agent, active_run_count: -1 }] }).success).toBe(false);
  client.clear();
});

test("filtered directories preserve the workspace scope and encode literal search text", async () => {
  const { api, fetch } = fakeApi();
  const client = new QueryClient();
  const options = membersQueryOptions(api, "ws1", "a+b@example.test", "guests");
  await client.fetchQuery(options);
  const url = new URL(String(fetch.mock.calls[0]?.[0]));
  expect(url.searchParams.get("q")).toBe("a+b@example.test");
  expect(url.searchParams.get("group")).toBe("guests");
  expect(options.queryKey).not.toEqual(membersQueryOptions(api, "ws1").queryKey);
  client.clear();
});
