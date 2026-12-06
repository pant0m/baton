import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  authKeys,
  ChatSchema,
  createApiClient,
  createMemoryStorage,
  createIssueViewStore,
  DaemonSetupTokenResponseSchema,
  inviteKeys,
  normalizeChatListFilters,
  publicInviteQueryOptions,
  workspaceInvitesQueryOptions,
  workKeys,
} from "../index";

const now = "2026-11-30T00:00:00Z";
const expires = "2026-12-07T00:00:00Z";

test("members, invites, and daemon setup token endpoints parse payloads and send expected scopes", async () => {
  const requests: { url: string; method: string; wsHeader: string | null; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const wsHeader = new Headers(init?.headers).get("X-Workspace-ID");
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    requests.push({ url, method, wsHeader, body });

    if (url.endsWith("/api/members/u-2") && method === "PATCH") {
      return Response.json({
        member: { user_id: "u-2", name: "Bob", email: "bob@example.test", role: "admin", created_at: now },
      });
    }
    if (url.endsWith("/api/members/u-2") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/api/workspace/invites") && method === "GET") {
      return Response.json({
        invites: [{
          id: "inv-1",
          workspace_id: "ws-1",
          email: "carol@example.test",
          role: "member",
          token_prefix: "bati_abc123",
          invited_by: "u-1",
          inviter_name: "Alice",
          expires_at: expires,
          accepted_by: null,
          accepted_at: null,
          revoked_at: null,
          created_at: now,
        }],
      });
    }
    if (url.endsWith("/api/workspace/invites") && method === "POST") {
      return Response.json({
        invite: {
          id: "inv-2",
          workspace_id: "ws-1",
          email: "",
          role: "admin",
          token_prefix: "bati_xyz",
          invited_by: "u-1",
          inviter_name: "Alice",
          expires_at: expires,
          created_at: now,
        },
        invite_url: "https://baton.test/invite/bati_xyz",
        email_sent: false,
      }, { status: 201 });
    }
    if (url.endsWith("/api/workspace/invites/inv-2") && method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/api/invites/bati_xyz") && method === "GET") {
      return Response.json({
        invite: {
          id: "inv-2",
          workspace_id: "ws-1",
          workspace_name: "Acme Inc",
          workspace_slug: "acme",
          email: "",
          role: "admin",
          inviter_name: "Alice",
          status: "pending",
          expires_at: expires,
        },
      });
    }
    if (url.endsWith("/api/invites/bati_xyz/accept") && method === "POST") {
      return Response.json({
        workspace: { id: "ws-1", name: "Acme Inc", slug: "acme", issue_prefix: "ACM", role: "admin" },
      });
    }
    if (url.endsWith("/api/daemon/setup-tokens") && method === "POST") {
      return Response.json({
        id: "tok-1",
        token: "bats_secret",
        token_prefix: "bats_sec",
        expires_at: expires,
        context_url: "https://baton.test/api/daemon/setup/context",
        install_script_url: "https://baton.test/api/cli/install.sh",
        prompt: "Run setup",
      }, { status: 201 });
    }
    if (url.includes("/api/chats") && method === "GET") {
      return Response.json({ chats: [], next_cursor: null });
    }
    return new Response(null, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", getWorkspaceId: () => "ws-1", fetch });

  const updated = await api.updateMemberRole("u-2", "admin", { workspaceId: "ws-1" });
  expect(updated).toEqual({
    userId: "u-2", name: "Bob", email: "bob@example.test", avatar: "", role: "admin", createdAt: now,
  });
  await api.removeMember("u-2", { workspaceId: "ws-1" });

  const client = new QueryClient();
  const invites = await client.fetchQuery(workspaceInvitesQueryOptions(api, "ws-1"));
  expect(invites.invites).toHaveLength(1);
  expect(invites.invites[0]?.inviterName).toBe("Alice");

  const created = await api.createWorkspaceInvite({ role: "admin" }, { workspaceId: "ws-1" });
  expect(created.inviteUrl).toBe("https://baton.test/invite/bati_xyz");
  expect(created.emailSent).toBe(false);
  await api.revokeWorkspaceInvite("inv-2", { workspaceId: "ws-1" });

  const pub = await client.fetchQuery(publicInviteQueryOptions(api, "bati_xyz"));
  expect(pub.workspaceSlug).toBe("acme");
  expect(pub.status).toBe("pending");
  expect(client.getQueryData(inviteKeys.public("bati_xyz"))).toEqual(pub);

  const accepted = await api.acceptInvite("bati_xyz");
  expect(accepted).toEqual({ id: "ws-1", name: "Acme Inc", slug: "acme", issuePrefix: "ACM", role: "admin", agentIssueCompletion: "allowed" });

  // Public invite endpoints omit X-Workspace-ID.
  const publicReq = requests.find(r => r.url.endsWith("/api/invites/bati_xyz"));
  const acceptReq = requests.find(r => r.url.endsWith("/api/invites/bati_xyz/accept"));
  expect(publicReq?.wsHeader).toBeNull();
  expect(acceptReq?.wsHeader).toBeNull();

  const setupToken = await api.createDaemonSetupToken({ workspaceId: "ws-1" });
  expect(setupToken.tokenPrefix).toBe("bats_sec");
  expect(setupToken.prompt).toBe("Run setup");
  expect(DaemonSetupTokenResponseSchema.parse({
    id: "t", token: "tok", token_prefix: "bats_", expires_at: expires, prompt: "hello",
  })).toMatchObject({ contextUrl: "", installScriptUrl: "", prompt: "hello" });

  await api.listChats({ visibility: "workspace" }, { workspaceId: "ws-1" });
  await api.listChats({ visibility: "all" }, { workspaceId: "ws-1" });
  expect(requests.some(r => r.url === "https://baton.test/api/chats?visibility=workspace")).toBe(true);
  expect(requests.some(r => r.url === "https://baton.test/api/chats")).toBe(true);
  client.clear();
});

test("ChatSchema parses shared visibility and auto_mode with safe fallbacks", () => {
  const base = {
    id: "c1", workspace_id: "ws-1", owner_user_id: "u1", agent_id: "a1", title: "Team standup",
    created_at: now, updated_at: now,
  };
  expect(ChatSchema.parse({ ...base, visibility: "workspace", auto_mode: true })).toMatchObject({
    visibility: "workspace", autoMode: true,
  });
  expect(ChatSchema.parse({ ...base, visibility: "future-scope" })).toMatchObject({
    visibility: "private", autoMode: false,
  });
  expect(normalizeChatListFilters({ visibility: "all" })).toEqual({ includeArchived: false });
  expect(normalizeChatListFilters({ visibility: "workspace" })).toEqual({ includeArchived: false, visibility: "workspace" });
});

test("realtime sync invalidates members, me, and invites on member:changed and invite:changed", () => {
  const client = new QueryClient();
  client.setQueryData(workKeys.members("ws-1"), { members: [], truncated: false });
  client.setQueryData(workKeys.invites("ws-1"), { invites: [], truncated: false });
  client.setQueryData(authKeys.me, { user: { id: "u1", email: "a@b.c", name: "A", aboutMe: "" }, workspaces: [] });

  applyRealtimeEvents(client, "ws-1", [
    { type: "member:changed", workspace_id: "ws-1", actor: null, payload: { id: "u2" } },
    { type: "invite:changed", workspace_id: "ws-1", actor: null, payload: { id: "inv-1" } },
  ]);

  expect(client.getQueryState(workKeys.members("ws-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.invites("ws-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(authKeys.me)?.isInvalidated).toBe(true);
  client.clear();
});

test("issue view store persists collapsedColumns and ignores legacy unknown keys", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "ws-1", "u-1");
  expect(store.getState().collapsedColumns).toEqual([]);
  expect(store.getState().collapsedColumnsConfigured).toBe(false);

  store.getState().setCollapsedColumns(["backlog"], { configured: false });
  expect(store.getState().collapsedColumns).toEqual(["backlog"]);
  expect(store.getState().collapsedColumnsConfigured).toBe(false);

  store.getState().toggleCollapsedColumn("backlog");
  expect(store.getState().collapsedColumns).toEqual([]);
  expect(store.getState().collapsedColumnsConfigured).toBe(true);

  store.getState().toggleCollapsedColumn("done");
  const restored = createIssueViewStore(storage, "ws-1", "u-1").getState();
  expect(restored.collapsedColumns).toEqual(["done"]);
  expect(restored.collapsedColumnsConfigured).toBe(true);

  const legacyStorage = createMemoryStorage();
  legacyStorage.setItem(
    "baton.issue-view.ws-1.u-2",
    JSON.stringify({
      state: { view: "board", collapsedColumns: ["backlog"], collapsedColumnsConfigured: true, chiefSplitOpen: true },
      version: 0,
    }),
  );
  const migrated = createIssueViewStore(legacyStorage, "ws-1", "u-2").getState();
  expect(migrated.collapsedColumns).toEqual(["backlog"]);
  expect(migrated.collapsedColumnsConfigured).toBe(true);
});
