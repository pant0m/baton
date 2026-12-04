// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createApiClient } from "../api/client";
import { ApiError } from "../api/errors";
import { applyRealtimeEvents } from "../realtime/sync";
import { workKeys } from "../workspace/work-keys";
import {
  ChatPinnedAgentListSchema,
  ChatPinnedAgentSchema,
  chatPinnedAgentsQueryOptions,
  usePinChatAgent,
  useReorderChatPinnedAgents,
  useUnpinChatAgent,
} from "./index";

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

const wsId = "11111111-1111-1111-1111-111111111111";
const otherWsId = "22222222-2222-2222-2222-222222222222";
const agentA = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa";
const agentB = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb";

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
});
afterEach(() => client.clear());

test("ChatPinnedAgent schemas provide defaults for optional fields and reject malformed server data", () => {
  expect(ChatPinnedAgentSchema.parse({ agent_id: agentA })).toEqual({
    agentId: agentA,
    position: 0,
    createdAt: "",
  });
  expect(ChatPinnedAgentListSchema.parse({})).toEqual({ pinnedAgents: [] });
  expect(ChatPinnedAgentListSchema.parse({
    pinned_agents: [{ agent_id: agentA, position: 2, created_at: "2026-12-01T00:00:00Z", extra: "ignored" }],
  })).toEqual({
    pinnedAgents: [{ agentId: agentA, position: 2, createdAt: "2026-12-01T00:00:00Z" }],
  });

  expect(() => ChatPinnedAgentSchema.parse({ agent_id: 123 })).toThrow();
  expect(() => ChatPinnedAgentSchema.parse({ agent_id: agentA, position: -1 })).toThrow();
  expect(() => ChatPinnedAgentListSchema.parse({ pinned_agents: "bad" })).toThrow();
});

test("chat pinned agents API client methods send expected requests and handle invalid server payloads", async () => {
  const calls: { method: string; path: string; body: unknown; ws: string | null }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
    const parsedUrl = new URL(String(url));
    const headers = new Headers(init?.headers);
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method: init?.method ?? "GET", path: parsedUrl.pathname, body, ws: headers.get("X-Workspace-ID") });

    if (parsedUrl.pathname === "/api/chat/pinned-agents" && (init?.method ?? "GET") === "GET") {
      return Response.json({ pinned_agents: [{ agent_id: agentA, position: 0, created_at: "2026-12-01T00:00:00Z" }] });
    }
    if (parsedUrl.pathname === "/api/chat/pinned-agents" && init?.method === "POST") {
      return Response.json({ agent_id: agentB, position: 1, created_at: "2026-12-01T00:01:00Z" }, { status: 201 });
    }
    if (parsedUrl.pathname === `/api/chat/pinned-agents/${agentA}` && init?.method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    if (parsedUrl.pathname === "/api/chat/pinned-agents/order" && init?.method === "PUT") {
      return Response.json({
        pinned_agents: [
          { agent_id: agentB, position: 0, created_at: "2026-12-01T00:01:00Z" },
          { agent_id: agentA, position: 1, created_at: "2026-12-01T00:00:00Z" },
        ],
      });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => wsId });

  const listed = await api.listChatPinnedAgents({ workspaceId: wsId });
  expect(listed.pinnedAgents).toEqual([{ agentId: agentA, position: 0, createdAt: "2026-12-01T00:00:00Z" }]);

  const pinned = await api.pinChatAgent(agentB, { workspaceId: wsId });
  expect(pinned).toEqual({ agentId: agentB, position: 1, createdAt: "2026-12-01T00:01:00Z" });

  await api.unpinChatAgent(agentA, { workspaceId: wsId });

  const reordered = await api.reorderChatPinnedAgents([agentB, agentA], { workspaceId: wsId });
  expect(reordered.pinnedAgents.map(item => item.agentId)).toEqual([agentB, agentA]);

  expect(calls).toEqual([
    { method: "GET", path: "/api/chat/pinned-agents", body: undefined, ws: wsId },
    { method: "POST", path: "/api/chat/pinned-agents", body: { agent_id: agentB }, ws: wsId },
    { method: "DELETE", path: `/api/chat/pinned-agents/${agentA}`, body: undefined, ws: wsId },
    { method: "PUT", path: "/api/chat/pinned-agents/order", body: { agent_ids: [agentB, agentA] }, ws: wsId },
  ]);

  const badFetch = vi.fn<typeof globalThis.fetch>(async () => Response.json({ pinned_agents: [{ agent_id: 999 }] }));
  const badApi = createApiClient({ baseUrl: "https://baton.test", fetch: badFetch, getWorkspaceId: () => wsId });
  await expect(badApi.listChatPinnedAgents({ workspaceId: wsId })).rejects.toMatchObject({ code: "invalid_response" });
});

test("reorder mutation updates optimistically, rolls back on failure, and pin/unpin invalidate cache", async () => {
  const serverPins = [
    { agent_id: agentA, position: 0, created_at: "2026-12-01T00:00:00Z" },
    { agent_id: agentB, position: 1, created_at: "2026-12-01T00:01:00Z" },
  ];
  let resolveReorder!: (res: Response) => void;
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
    const path = new URL(String(url)).pathname;
    if (path === "/api/chat/pinned-agents" && (init?.method ?? "GET") === "GET") {
      return Response.json({ pinned_agents: serverPins });
    }
    if (path === "/api/chat/pinned-agents" && init?.method === "POST") {
      return Response.json(
        { error: { code: "chat_pinned_agent_limit", message: "at most 8 chat agents can be pinned" } },
        { status: 409 },
      );
    }
    if (path === `/api/chat/pinned-agents/${agentA}` && init?.method === "DELETE") {
      return new Response(null, { status: 204 });
    }
    if (path === "/api/chat/pinned-agents/order" && init?.method === "PUT") {
      return new Promise<Response>(resolve => {
        resolveReorder = resolve;
      });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => wsId });
  const key = workKeys.chatPinnedAgents(wsId);
  await client.fetchQuery(chatPinnedAgentsQueryOptions(api, wsId));

  const reorder = useReorderChatPinnedAgents(api, wsId);
  const reorderPromise = reorder.mutateAsync([agentB, agentA]).catch(() => undefined);

  await vi.waitFor(() => {
    const cached = client.getQueryData<{ pinnedAgents: { agentId: string }[] }>(key);
    expect(cached?.pinnedAgents.map(p => p.agentId)).toEqual([agentB, agentA]);
  });

  resolveReorder(Response.json(
    { error: { code: "validation", field: "agent_ids", message: "stale" } },
    { status: 400 },
  ));
  await reorderPromise;
  expect(client.getQueryData<{ pinnedAgents: { agentId: string }[] }>(key)?.pinnedAgents.map(p => p.agentId)).toEqual([
    agentA,
    agentB,
  ]);

  const pin = usePinChatAgent(api, wsId);
  await expect(pin.mutateAsync(agentB)).rejects.toBeInstanceOf(ApiError);
  expect(client.getQueryState(key)?.isInvalidated).toBe(true);

  await client.fetchQuery(chatPinnedAgentsQueryOptions(api, wsId));
  expect(client.getQueryState(key)?.isInvalidated).toBe(false);
  const unpin = useUnpinChatAgent(api, wsId);
  await unpin.mutateAsync(agentA);
  expect(client.getQueryState(key)?.isInvalidated).toBe(true);
});

test("realtime chat_pinned_agents:changed and agent:changed invalidate pinned chat agents for matching workspace only", () => {
  const key = workKeys.chatPinnedAgents(wsId);
  const otherKey = workKeys.chatPinnedAgents(otherWsId);
  client.setQueryData(key, { pinnedAgents: [] });
  client.setQueryData(otherKey, { pinnedAgents: [] });

  applyRealtimeEvents(client, wsId, [
    { type: "chat_pinned_agents:changed", workspace_id: otherWsId, actor: null, payload: {} },
  ]);
  expect(client.getQueryState(key)?.isInvalidated).toBe(false);

  applyRealtimeEvents(client, wsId, [
    { type: "chat_pinned_agents:changed", workspace_id: wsId, actor: null, payload: {} },
  ]);
  expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  expect(client.getQueryState(otherKey)?.isInvalidated).toBe(false);

  client.setQueryData(key, { pinnedAgents: [] });
  applyRealtimeEvents(client, wsId, [
    { type: "agent:changed", workspace_id: wsId, actor: null, payload: { id: agentA } },
  ]);
  expect(client.getQueryState(key)?.isInvalidated).toBe(true);
});
