import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  canAdministerWorkspace,
  createApiClient,
  guestProjectsQueryOptions,
  isWorkspaceGuest,
  MemberSchema,
  WorkspaceInviteSchema,
  WorkspaceSchema,
  workKeys,
} from "../index";

const now = "2026-12-01T00:00:00Z";

test("guest roles parse and keep their limits", () => {
  expect(WorkspaceSchema.parse({ id: "ws", name: "W", slug: "w", issue_prefix: "W", role: "guest" }).role).toBe("guest");
  expect(WorkspaceSchema.parse({ id: "ws", name: "W", slug: "w", issue_prefix: "W", role: "auditor" }).role).toBe("member");
  expect(["owner", "admin", "member", "guest"].map(role => canAdministerWorkspace(role as never))).toEqual([true, true, false, false]);
  expect(isWorkspaceGuest("guest")).toBe(true);
  expect(isWorkspaceGuest("member")).toBe(false);
});

test("members report a guest's project count and invites their projects", () => {
  expect(MemberSchema.parse({ user_id: "g", name: "Gia", email: "g@example.test", role: "guest", project_count: 3 }))
    .toMatchObject({ role: "guest", projectCount: 3 });
  expect(MemberSchema.parse({ user_id: "m", name: "Max", email: "m@example.test", role: "member", project_count: "x" }))
    .not.toHaveProperty("projectCount");
  const invite = {
    id: "i", workspace_id: "ws", email: "", role: "guest", token_prefix: "bati_x", invited_by: "u", expires_at: now, created_at: now,
  };
  expect(WorkspaceInviteSchema.parse({ ...invite, project_ids: ["p1", "p2"] }).projectIds).toEqual(["p1", "p2"]);
  expect(WorkspaceInviteSchema.parse(invite).projectIds).toEqual([]);
});

test("guest invites and project grants send their projects", async () => {
  const requests: { url: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    requests.push({ url, method, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    if (url.endsWith("/api/workspace/invites")) {
      return Response.json({
        invite: {
          id: "i", workspace_id: "ws", email: "", role: "guest", token_prefix: "bati_x", invited_by: "u",
          expires_at: now, created_at: now, project_ids: ["p1"],
        },
        invite_url: "https://baton.test/invite/bati_x",
      }, { status: 201 });
    }
    return Response.json({ project_ids: method === "PUT" ? ["p2"] : ["p1"] });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", getWorkspaceId: () => "ws", fetch });
  await expect(api.createWorkspaceInvite({ role: "guest", projectIds: ["p1"] })).resolves.toMatchObject({ invite: { projectIds: ["p1"] } });
  await api.createWorkspaceInvite({ role: "member", projectIds: [] });
  await expect(api.getGuestProjects("g/1")).resolves.toEqual({ projectIds: ["p1"] });
  await expect(api.setGuestProjects("g/1", ["p2"])).resolves.toEqual({ projectIds: ["p2"] });
  expect(requests.map(({ url, method, body }) => [url.replace("https://baton.test", ""), method, body])).toEqual([
    ["/api/workspace/invites", "POST", { email: "", role: "guest", project_ids: ["p1"] }],
    ["/api/workspace/invites", "POST", { email: "", role: "member" }],
    ["/api/members/g%2F1/projects", "GET", undefined],
    ["/api/members/g%2F1/projects", "PUT", { project_ids: ["p2"] }],
  ]);
  expect(guestProjectsQueryOptions(api, "ws", "g").queryKey).toEqual(workKeys.guestProjects("ws", "g"));
});

test("a membership change refreshes what the reader may open", () => {
  const client = new QueryClient();
  const keys = [workKeys.projects("ws"), workKeys.guestProjects("ws", "g"), workKeys.docs("ws", {}), workKeys.issues("ws", {})];
  for (const key of keys) client.setQueryData(key, { stale: false });
  applyRealtimeEvents(client, "ws", [{ type: "member:changed", workspace_id: "ws", payload: { id: "g" }, actor: null }]);
  for (const key of keys) expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  client.clear();
});
