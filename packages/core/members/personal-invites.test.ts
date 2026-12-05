import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  applyRealtimeEvents, authKeys, createApiClient, inviteKeys, PersonalInviteListSchema,
  personalInvitesQueryOptions, PublicInviteSchema, WorkspaceInviteSchema, workKeys,
} from "../index";

const row = {
  id: "invite", workspace_id: "inviting-team", workspace_name: "Inviting team", workspace_slug: "inviting-team",
  email: "recipient@example.test", inviter_name: "Alex", role: "guest", project_count: 2,
  created_at: "2026-12-01T00:00:00Z", expires_at: "2026-12-08T00:00:00Z",
};

test("personal invitation requests use the signed-in account and the server's workspace response", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    expect(new Headers(init?.headers).has("X-Workspace-ID")).toBe(false);
    const path = new URL(String(input)).pathname;
    if (path === "/api/me/invites") return Response.json({ invites: [row] });
    expect(init?.method).toBe("POST");
    if (path === "/api/me/invites/invite/accept") {
      return Response.json({ workspace: { id: row.workspace_id, name: row.workspace_name, slug: row.workspace_slug, issue_prefix: "INV", role: "guest" } });
    }
    expect(["/api/me/invites/invite/decline", "/api/invites/bati_link/decline"]).toContain(path);
    return new Response(null, { status: 204 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", getWorkspaceId: () => "other-team", fetch });
  const client = new QueryClient();
  const list = await client.fetchQuery(personalInvitesQueryOptions(api, "recipient"));
  expect(list).toMatchObject([{ id: row.id, workspaceName: row.workspace_name, projectCount: 2 }]);
  await expect(api.acceptPersonalInvite(row.id)).resolves.toMatchObject({ slug: row.workspace_slug, role: "guest" });
  await api.declinePersonalInvite(row.id);
  await api.declineInvite("bati_link");
  expect(fetch).toHaveBeenCalledTimes(4);
});

test("invitation schemas handle older fields, unfamiliar roles and statuses, and bad payloads", () => {
  expect(WorkspaceInviteSchema.parse({ ...row, invited_by: "inviter" }).declinedAt).toBeNull();
  expect(WorkspaceInviteSchema.parse({ ...row, invited_by: "inviter", declined_at: row.created_at }).declinedAt).toBe(row.created_at);
  expect(PublicInviteSchema.parse({ ...row, status: "declined" }).status).toBe("declined");
  expect(PublicInviteSchema.parse({ ...row, status: "future" }).status).toBe("unknown");
  expect(PersonalInviteListSchema.parse({ invites: [{ ...row, role: "future", project_count: -1, inviter_name: null }] }))
    .toMatchObject([{ role: "member", projectCount: 0, inviterName: "" }]);
  expect(PersonalInviteListSchema.safeParse({ invites: [{ ...row, expires_at: "invalid" }] }).success).toBe(false);
  expect(PersonalInviteListSchema.safeParse({ invites: [{ ...row, email: "" }] }).success).toBe(false);
});

test.each([null, "other-team"])("personal notifications invalidate the account across workspace scope %s", scope => {
  const client = new QueryClient();
  const key = [...inviteKeys.personal, "recipient"];
  client.setQueryData(key, []);
  client.setQueryData(authKeys.me, {});
  client.setQueryData(workKeys.invites(row.workspace_id), []);
  applyRealtimeEvents(client, scope, [{ type: "personal_invites:changed", workspace_id: row.workspace_id, actor: null, payload: {} }]);
  expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  expect(client.getQueryState(authKeys.me)?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.invites(row.workspace_id))?.isInvalidated).toBe(false);
});
