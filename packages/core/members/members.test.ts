import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import { createApiClient, membersQueryOptions } from "../index";

const rows = [
  { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
  { user_id: "bob", name: "Bob", email: "bob@example.test", role: "future-role" },
];

function fakeApi() {
  const fetch = vi.fn<typeof globalThis.fetch>(async () => Response.json({ members: rows }));
  return { fetch, api: createApiClient({ baseUrl: "https://baton.test", getWorkspaceId: () => "ws1", fetch }) };
}

test("listMembers requests the workspace member list and parses roles and IDs", async () => {
  const { api, fetch } = fakeApi();
  await expect(api.listMembers()).resolves.toEqual({ members: [
    { userId: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
    { userId: "bob", name: "Bob", email: "bob@example.test", role: "member" },
  ] });
  expect(fetch).toHaveBeenCalledWith("https://baton.test/api/members", expect.objectContaining({ method: "GET" }));
  expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-Workspace-ID")).toBe("ws1");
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
