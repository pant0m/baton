import { MutationObserver, QueryClient, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  SquadArchiveResultSchema,
  SquadSchema,
  archiveSquad,
  createApiClient,
  createSquad,
  getSquad,
  listSquads,
  squadKeys,
  squadQueryOptions,
  squadsQueryOptions,
  updateSquad,
  useArchiveSquad,
  useCreateSquad,
  useUpdateSquad,
  workKeys,
} from "../index";

const now = "2026-11-27T01:00:00Z";
const ws = "ws-1";
const squadId = "squad/1";

const wireMember = {
  member_type: "agent",
  member_id: "agent-1",
  role: "Tech Lead",
  position: 0,
  is_leader: true,
  created_at: now,
};

const wireSquad = {
  id: squadId,
  workspace_id: ws,
  name: "Platform",
  description: "Backend & infra",
  instructions: "Ship reliably",
  mode: "direct_handoff",
  leader_agent_id: "agent-1",
  members: [wireMember],
  created_by: "user-1",
  archived_at: null,
  created_at: now,
  updated_at: now,
};

const parsedSquad = {
  id: squadId,
  workspaceId: ws,
  name: "Platform",
  description: "Backend & infra",
  instructions: "Ship reliably",
  mode: "direct_handoff",
  leaderAgentId: "agent-1",
  members: [{
    memberType: "agent",
    memberId: "agent-1",
    role: "Tech Lead",
    position: 0,
    isLeader: true,
    createdAt: now,
  }],
  createdBy: "user-1",
  archivedAt: null,
  createdAt: now,
  updatedAt: now,
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("SquadSchema handles defaults and unknown enum fallbacks", () => {
  const minimal = SquadSchema.parse({
    id: "sq-2",
    workspace_id: ws,
    name: "Minimal",
    mode: "future_mode",
    leader_agent_id: "agent-1",
    members: [{ member_type: "future_type", member_id: "m-1" }],
    created_by: "user-1",
    created_at: now,
    updated_at: now,
  });
  expect(minimal).toEqual({
    id: "sq-2",
    workspaceId: ws,
    name: "Minimal",
    description: "",
    instructions: "",
    mode: "unknown",
    leaderAgentId: "agent-1",
    members: [{
      memberType: "unknown",
      memberId: "m-1",
      role: "",
      position: 0,
      isLeader: false,
      createdAt: null,
    }],
    createdBy: "user-1",
    archivedAt: null,
    createdAt: now,
    updatedAt: now,
  });

  const archiveResult = SquadArchiveResultSchema.parse({ squad: wireSquad });
  expect(archiveResult).toEqual({
    squad: parsedSquad,
    transferredIssues: 0,
    transferredWorkflowSteps: 0,
  });
});

test("squad client functions map endpoints, methods, payloads, and envelopes", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ squads: [wireSquad] }))
    .mockResolvedValueOnce(Response.json({ squads: [wireSquad] }))
    .mockResolvedValueOnce(Response.json({ squad: wireSquad }))
    .mockResolvedValueOnce(Response.json({ squad: wireSquad }, { status: 201 }))
    .mockResolvedValueOnce(Response.json({ squad: { ...wireSquad, name: "Renamed" } }))
    .mockResolvedValueOnce(Response.json({
      squad: { ...wireSquad, archived_at: now },
      transferred_issues: 3,
      transferred_workflow_steps: 2,
    }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(listSquads(api)).resolves.toEqual({ squads: [parsedSquad] });
  await expect(listSquads(api, { includeArchived: true })).resolves.toEqual({ squads: [parsedSquad] });
  await expect(getSquad(api, squadId)).resolves.toEqual(parsedSquad);
  await expect(createSquad(api, {
    name: "Platform",
    description: "Backend & infra",
    instructions: "Ship reliably",
    mode: "direct_handoff",
    leaderAgentId: "agent-1",
    members: [{ memberType: "agent", memberId: "agent-1", role: "Tech Lead" }],
  })).resolves.toEqual(parsedSquad);
  await expect(updateSquad(api, squadId, { name: "Renamed" })).resolves.toEqual({ ...parsedSquad, name: "Renamed" });
  await expect(archiveSquad(api, squadId)).resolves.toEqual({
    squad: { ...parsedSquad, archivedAt: now },
    transferredIssues: 3,
    transferredWorkflowSteps: 2,
  });

  expect(fetch.mock.calls.map(([url, init]) => [init?.method, url])).toEqual([
    ["GET", "/api/squads"],
    ["GET", "/api/squads?include_archived=true"],
    ["GET", "/api/squads/squad%2F1"],
    ["POST", "/api/squads"],
    ["PATCH", "/api/squads/squad%2F1"],
    ["POST", "/api/squads/squad%2F1/archive"],
  ]);
  expect(JSON.parse(String(fetch.mock.calls[3]?.[1]?.body))).toEqual({
    name: "Platform",
    description: "Backend & infra",
    instructions: "Ship reliably",
    mode: "direct_handoff",
    leader_agent_id: "agent-1",
    members: [{ member_type: "agent", member_id: "agent-1", role: "Tech Lead" }],
  });
});

test("squadKeys and query options scope caches by workspace", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ squads: [wireSquad] }))
    .mockResolvedValueOnce(Response.json({ squad: wireSquad }));
  const api = createApiClient({ baseUrl: "", fetch });

  const listOpts = squadsQueryOptions(api, ws, { includeArchived: true });
  const detailOpts = squadQueryOptions(api, ws, squadId);
  expect(listOpts.queryKey).toEqual(squadKeys.list(ws, true));
  expect(listOpts.queryKey).toEqual(workKeys.squads(ws, true));
  expect(detailOpts.queryKey).toEqual(squadKeys.detail(ws, squadId));
  expect(detailOpts.queryKey).toEqual(workKeys.squad(ws, squadId));

  await expect(client.fetchQuery(listOpts)).resolves.toEqual({ squads: [parsedSquad] });
  await expect(client.fetchQuery(detailOpts)).resolves.toEqual(parsedSquad);
});

test("squad queries pin captured workspaceId and pass signal even when active workspace changes", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ squads: [wireSquad] }))
    .mockResolvedValueOnce(Response.json({ squad: wireSquad }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "ws-B" });

  await client.fetchQuery(squadsQueryOptions(api, "ws-A"));
  await client.fetchQuery(squadQueryOptions(api, "ws-A", squadId));

  expect(fetch).toHaveBeenCalledTimes(2);
  for (const [, init] of fetch.mock.calls) {
    expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe("ws-A");
    expect(init?.signal).toBeInstanceOf(AbortSignal);
  }
});

test("squad mutations invalidate the expected workspace query families", async () => {
  const listActive = squadKeys.list(ws, false);
  const listArchived = squadKeys.list(ws, true);
  const detail = squadKeys.detail(ws, squadId);
  const otherDetail = squadKeys.detail(ws, "other");
  const otherWsList = squadKeys.list("other-ws");
  const issuesList = workKeys.issues(ws, {});
  const issueDetail = workKeys.issue(ws, "issue-1");
  const workflowsList = workKeys.workflows(ws);
  const runsList = workKeys.runs(ws);
  const issueRuns = workKeys.issueRuns(ws, "issue-1");
  const allKeys: QueryKey[] = [
    listActive, listArchived, detail, otherDetail, otherWsList,
    issuesList, issueDetail, workflowsList, runsList, issueRuns,
  ];
  const seed = () => {
    for (const key of allKeys) client.setQueryData(key, "before");
  };
  const invalidated = () => allKeys.filter(key => client.getQueryState(key)?.isInvalidated);

  const api = {
    ...createApiClient({ baseUrl: "" }),
    createSquad: vi.fn().mockResolvedValue(parsedSquad),
    updateSquad: vi.fn().mockResolvedValue(parsedSquad),
    archiveSquad: vi.fn()
      .mockResolvedValueOnce({ squad: parsedSquad, transferredIssues: 0, transferredWorkflowSteps: 0 })
      .mockResolvedValueOnce({ squad: parsedSquad, transferredIssues: 2, transferredWorkflowSteps: 1 }),
  };

  seed();
  await useCreateSquad(api, ws).mutateAsync({
    name: "Platform", mode: "leader_dispatch", leaderAgentId: "agent-1",
    members: [{ memberType: "agent", memberId: "agent-1" }],
  });
  expect(invalidated()).toEqual([listActive, listArchived, detail]);

  seed();
  await useUpdateSquad(api, ws).mutateAsync({ id: squadId, input: { name: "Platform 2" } });
  expect(invalidated()).toEqual([listActive, listArchived, detail]);

  seed();
  await useArchiveSquad(api, ws).mutateAsync(squadId);
  expect(invalidated()).toEqual([listActive, listArchived, detail, runsList, issueRuns]);

  seed();
  await useArchiveSquad(api, ws).mutateAsync(squadId);
  expect(invalidated()).toEqual([
    listActive, listArchived, detail, issuesList, issueDetail, workflowsList, runsList, issueRuns,
  ]);
});
