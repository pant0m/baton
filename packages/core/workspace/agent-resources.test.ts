import { MutationObserver, QueryClient, QueryObserver, type FetchQueryOptions, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  agentMCPServersQueryOptions, agentPrivateMCPServersQueryOptions, agentQueryOptions, agentSkillsQueryOptions,
  agentsQueryOptions, createApiClient, localSkillsQueryOptions, mcpServersQueryOptions, paths, runtimeModelsQueryOptions,
  runtimesQueryOptions,
  skillQueryOptions, skillsQueryOptions,
  useArchiveAgentMutation, useBindAgentMCPMutation, useBindAgentSkillMutation, useCreateAgentMutation,
  useCreateAgentPrivateMCPMutation, useCreateMCPServerMutation, useCreateSkillMutation, useDeleteAgentPrivateMCPMutation,
  useDeleteMCPServerMutation, useDeleteSkillFileMutation, useDeleteSkillMutation, useGenerateAgentDraftMutation,
  useImportSkillGitHubMutation, useImportSkillRuntimeMutation, useImportSkillUploadMutation, useRefreshSkillMutation,
  useRefreshRuntimeModelsMutation, useRestoreAgentMutation, useSmokeTestAgentMutation, useUnbindAgentMCPMutation,
  useUnbindAgentSkillMutation, useUpdateAgentMutation,
  useUpdateAgentPrivateMCPMutation, useUpdateMCPServerMutation, useUpdateSkillMutation, useUpsertSkillFileMutation,
  workKeys, type ApiClient,
} from "../index";

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

const ws = "ws";
const other = "other";
const agentId = "a";
const skillId = "s";
const serverId = "m";
const file = { relPath: "guide.md", content: "Review" };
const agent = { id: agentId };
const skill = { id: skillId };
const agentList = workKeys.agents(ws);
const archivedList = workKeys.agents(ws, true);
const agentDetail = workKeys.agent(ws, agentId);
const skillList = workKeys.skills(ws);
const skillDetail = workKeys.skill(ws, skillId);
const agentSkills = workKeys.agentSkills(ws, agentId);
const otherAgentSkills = workKeys.agentSkills(ws, other);
const mcpList = workKeys.mcpServers(ws);
const agentMCP = workKeys.agentMCPServers(ws, agentId);
const otherAgentMCP = workKeys.agentMCPServers(ws, other);
const privateMCP = workKeys.agentPrivateMCPServers(ws, agentId);
const stateKeys = [
  agentList, archivedList, agentDetail, workKeys.agent(ws, other), workKeys.agents(other, true),
  skillList, skillDetail, workKeys.skill(ws, other), workKeys.skills(other),
  agentSkills, otherAgentSkills, workKeys.agentSkills(other, agentId),
  mcpList, agentMCP, otherAgentMCP, privateMCP, workKeys.agentPrivateMCPServers(ws, other), workKeys.mcpServers(other),
];

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("query options pair workspace-scoped keys with the corresponding API requests", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async url => {
    switch (url) {
      case "/api/runtimes": return Response.json({ runtimes: [] });
      case "/api/runtimes/r/models": return Response.json({ models: [] });
      case "/api/runtimes/r/local-skills":
      case "/api/skills":
      case "/api/agents/a/skills": return Response.json({ skills: [] });
      case "/api/agents":
      case "/api/agents?include_archived=true": return Response.json({ agents: [] });
      case "/api/mcp-servers":
      case "/api/agents/a/mcp-servers": return Response.json({ mcp_servers: [] });
      case "/api/agents/a/private-mcp-servers": return Response.json({ private_mcp_servers: [] });
      default: return Response.json({ error: { code: "not_found", message: "Missing" } }, { status: 404 });
    }
  });
  const api = createApiClient({ baseUrl: "", fetch });
  async function fetchKey<TData, TKey extends QueryKey>(options: FetchQueryOptions<TData, Error, TData, TKey>) {
    await client.fetchQuery(options);
    return options.queryKey;
  }
  const listKeys = await Promise.all([
    fetchKey(runtimesQueryOptions(api, ws)), fetchKey(localSkillsQueryOptions(api, ws, "r")),
    fetchKey(runtimeModelsQueryOptions(api, ws, "r")),
    fetchKey(agentsQueryOptions(api, ws)), fetchKey(agentsQueryOptions(api, ws, { includeArchived: true })),
    fetchKey(skillsQueryOptions(api, ws)), fetchKey(agentSkillsQueryOptions(api, ws, agentId)),
    fetchKey(mcpServersQueryOptions(api, ws)), fetchKey(agentMCPServersQueryOptions(api, ws, agentId)),
    fetchKey(agentPrivateMCPServersQueryOptions(api, ws, agentId)),
  ]);
  const agentOptions = agentQueryOptions(api, ws, agentId);
  const skillOptions = skillQueryOptions(api, ws, skillId);
  await expect(client.fetchQuery(agentOptions)).rejects.toMatchObject({ code: "not_found" });
  await expect(client.fetchQuery(skillOptions)).rejects.toMatchObject({ code: "not_found" });
  expect(fetch.mock.calls.map(([path]) => path)).toEqual([
    "/api/runtimes", "/api/runtimes/r/local-skills", "/api/runtimes/r/models", "/api/agents", "/api/agents?include_archived=true",
    "/api/skills", "/api/agents/a/skills", "/api/mcp-servers", "/api/agents/a/mcp-servers",
    "/api/agents/a/private-mcp-servers", "/api/agents/a", "/api/skills/s",
  ]);
  expect([...listKeys, agentOptions.queryKey, skillOptions.queryKey]).toEqual([
    workKeys.runtimes(ws), workKeys.localSkills(ws, "r"), workKeys.runtimeModels(ws, "r"), agentList, archivedList,
    skillList, agentSkills, mcpList, agentMCP, privateMCP, agentDetail, skillDetail,
  ]);
});

test("runtime models share the probe policy and a forced refresh replaces an in-flight read on the same key", async () => {
  const otherModelsKey = workKeys.runtimeModels(ws, other);
  client.setQueryData(otherModelsKey, "before");
  let finishInitial!: (response: Response) => void;
  const initial = new Promise<Response>(resolve => { finishInitial = resolve; });
  const requests: Array<[string, string | null]> = [];
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async (url, init) => {
    requests.push([String(url), new Headers(init?.headers).get("X-Workspace-ID")]);
    return requests.length === 1 ? initial : Response.json({ default_model: "fresh", models: [{ id: "fresh" }] });
  });
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => other });
  const options = runtimeModelsQueryOptions(api, ws, "r");
  expect(options).toMatchObject({ staleTime: 60_000, retry: false });
  const observer = new QueryObserver(client, options);
  const unsubscribe = observer.subscribe(() => {});
  try {
    await vi.waitFor(() => expect(requests).toHaveLength(1));
    await useRefreshRuntimeModelsMutation(api, ws).mutateAsync("r");
    finishInitial(Response.json({ models: [{ id: "stale" }] }));
    await new Promise(resolve => setTimeout(resolve, 20));
    expect(observer.getCurrentResult().data)
      .toEqual({ defaultModel: "fresh", models: [{ id: "fresh", provider: "", modelId: "", name: "", thinkingLevels: [] }], unavailable: [] });
    expect(requests).toEqual([["/api/runtimes/r/models", ws], ["/api/runtimes/r/models?refresh=true", ws]]);
    expect(client.getQueryData(otherModelsKey)).toBe("before");
  } finally {
    finishInitial(Response.json({ models: [] }));
    unsubscribe();
  }
});

test("domain routes encode IDs and use the workspace slug", () => {
  expect([
    paths.agents(ws), paths.agent(ws, "a/b"), paths.runtimes(ws), paths.skills(ws), paths.skill(ws, "s #"),
    paths.mcpSettings(ws), paths.run(ws, "r?"),
  ]).toEqual(["/ws/agents", "/ws/agents/a%2Fb", "/ws/runtimes", "/ws/skills", "/ws/skills/s%20%23", "/ws/settings/mcp", "/ws/runs/r%3F"]);
});

type MutationCase = [string, (api: ApiClient) => Promise<unknown>, QueryKey[]];

test.each<MutationCase>([
  ["create agent", api => useCreateAgentMutation(api, ws).mutateAsync({ name: "Review" }), [agentList, archivedList, agentDetail]],
  ["update agent", api => useUpdateAgentMutation(api, ws).mutateAsync({ id: agentId, input: { envVars: { TOKEN: null } } }),
    [agentList, archivedList, agentDetail]],
  ["archive agent", api => useArchiveAgentMutation(api, ws).mutateAsync(agentId), [agentList, archivedList, agentDetail]],
  ["restore agent", api => useRestoreAgentMutation(api, ws).mutateAsync(agentId), [agentList, archivedList, agentDetail]],
  ["generate draft", api => useGenerateAgentDraftMutation(api).mutateAsync({ runtimeId: "r", prompt: "Review" }), []],
  ["create skill", api => useCreateSkillMutation(api, ws).mutateAsync({ name: "review", description: "Review", content: "# Skill" }), [skillList, skillDetail]],
  ["update skill", api => useUpdateSkillMutation(api, ws).mutateAsync({ id: skillId, input: { description: "Updated" } }),
    [skillList, skillDetail, agentSkills, otherAgentSkills]],
  ["delete skill", api => useDeleteSkillMutation(api, ws).mutateAsync(skillId), [skillList, skillDetail, agentSkills, otherAgentSkills]],
  ["upsert file", api => useUpsertSkillFileMutation(api, ws).mutateAsync({ id: skillId, input: file }), [skillList, skillDetail]],
  ["delete file", api => useDeleteSkillFileMutation(api, ws).mutateAsync({ id: skillId, path: file.relPath }), [skillList, skillDetail]],
  ["upload skill", api => useImportSkillUploadMutation(api, ws).mutateAsync({ archive: new Blob() }),
    [skillList, skillDetail, agentSkills, otherAgentSkills]],
  ["import from GitHub", api => useImportSkillGitHubMutation(api, ws).mutateAsync({ url: "https://github.com/example/repo" }),
    [skillList, skillDetail, agentSkills, otherAgentSkills]],
  ["import from runtime", api => useImportSkillRuntimeMutation(api, ws).mutateAsync({ runtimeId: "r", candidateId: "opaque" }),
    [skillList, skillDetail, agentSkills, otherAgentSkills]],
  ["refresh skill", api => useRefreshSkillMutation(api, ws).mutateAsync(skillId), [skillList, skillDetail, agentSkills, otherAgentSkills]],
  ["bind skill", api => useBindAgentSkillMutation(api, ws).mutateAsync({ agentId, skillId, enabled: false }), [agentSkills]],
  ["unbind skill", api => useUnbindAgentSkillMutation(api, ws).mutateAsync({ agentId, skillId }), [agentSkills]],
  ["create MCP", api => useCreateMCPServerMutation(api, ws).mutateAsync({ name: "Docs", transport: "stdio", command: "mcp" }), [mcpList]],
  ["update MCP", api => useUpdateMCPServerMutation(api, ws).mutateAsync({ id: serverId, input: { name: "Changed" } }),
    [mcpList, agentMCP, otherAgentMCP]],
  ["delete MCP", api => useDeleteMCPServerMutation(api, ws).mutateAsync(serverId), [mcpList, agentMCP, otherAgentMCP]],
  ["bind MCP", api => useBindAgentMCPMutation(api, ws).mutateAsync({ agentId, mcpServerId: serverId, enabled: false }), [mcpList, agentMCP]],
  ["unbind MCP", api => useUnbindAgentMCPMutation(api, ws).mutateAsync({ agentId, mcpServerId: serverId }), [mcpList, agentMCP]],
  ["create private MCP", api => useCreateAgentPrivateMCPMutation(api, ws).mutateAsync({
    agentId, input: { name: "Docs", transport: "http", url: "https://example.test", enabled: false },
  }), [privateMCP]],
  ["update private MCP", api => useUpdateAgentPrivateMCPMutation(api, ws).mutateAsync({ agentId, id: serverId, input: {} }), [privateMCP]],
  ["delete private MCP", api => useDeleteAgentPrivateMCPMutation(api, ws).mutateAsync({ agentId, id: serverId }), [privateMCP]],
])("%s invalidates the affected cache keys", async (name, run, expected) => {
  for (const key of stateKeys) client.setQueryData(key, "before");
  const api = {
    ...createApiClient({ baseUrl: "" }),
    createAgent: vi.fn().mockResolvedValue(agent), updateAgent: vi.fn().mockResolvedValue(agent),
    archiveAgent: vi.fn().mockResolvedValue(agent), restoreAgent: vi.fn().mockResolvedValue(agent),
    generateAgentDraft: vi.fn().mockResolvedValue({}),
    createSkill: vi.fn().mockResolvedValue(skill), updateSkill: vi.fn().mockResolvedValue(skill),
    deleteSkill: vi.fn().mockResolvedValue(undefined), upsertSkillFile: vi.fn().mockResolvedValue(file),
    deleteSkillFile: vi.fn().mockResolvedValue(undefined), refreshSkill: vi.fn().mockResolvedValue(skill),
    importSkillUpload: vi.fn().mockResolvedValue({ skill }), importSkillGitHub: vi.fn().mockResolvedValue({ skill }),
    importSkillRuntime: vi.fn().mockResolvedValue({ skill }), bindAgentSkill: vi.fn().mockResolvedValue({}),
    unbindAgentSkill: vi.fn().mockResolvedValue(undefined),
    createMCPServer: vi.fn().mockResolvedValue({}), updateMCPServer: vi.fn().mockResolvedValue({}),
    deleteMCPServer: vi.fn().mockResolvedValue(undefined), bindAgentMCP: vi.fn().mockResolvedValue({}),
    unbindAgentMCP: vi.fn().mockResolvedValue(undefined), createAgentPrivateMCP: vi.fn().mockResolvedValue({}),
    updateAgentPrivateMCP: vi.fn().mockResolvedValue({}), deleteAgentPrivateMCP: vi.fn().mockResolvedValue(undefined),
  };
  await run(api);
  expect(stateKeys.filter(key => client.getQueryState(key)?.isInvalidated ?? true)).toEqual(expected);
  if (name === "delete skill") expect(client.getQueryState(skillDetail)).toBeUndefined();
});

test("failed writes and skipped imports preserve cached reads", async () => {
  for (const key of stateKeys) client.setQueryData(key, "before");
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ action: "skipped", existing_id: skillId }))
    .mockResolvedValueOnce(Response.json({ error: { code: "mcp_name_conflict", message: "Conflict" } }, { status: 409 }));
  const api = createApiClient({ baseUrl: "", fetch });
  await useImportSkillRuntimeMutation(api, ws).mutateAsync({ runtimeId: "r", candidateId: "opaque", onConflict: "skip" });
  await expect(useCreateMCPServerMutation(api, ws).mutateAsync({ name: "Docs", transport: "stdio", command: "mcp" }))
    .rejects.toMatchObject({ code: "mcp_name_conflict" });
  for (const key of stateKeys) expect(client.getQueryState(key)?.isInvalidated).toBe(false);
});

test.each(["shared", "private"] as const)("creating a %s MCP server replaces a delayed initial list read", async scope => {
  const shared = scope === "shared";
  const path = shared ? "/api/mcp-servers" : "/api/agents/a/private-mcp-servers";
  const row = {
    id: serverId, name: "Docs", description: "", transport: "stdio",
    env_keys: [], header_keys: [], created_at: "2026-11-27T01:00:00Z", updated_at: "2026-11-27T01:00:00Z",
    ...(shared ? { assigned_agent_count: 0 } : { agent_id: agentId, enabled: true }),
  };
  const listKey = shared ? "mcp_servers" : "private_mcp_servers";
  let finishInitial!: (response: Response) => void;
  const initial = new Promise<Response>(resolve => { finishInitial = resolve; });
  let reads = 0;
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async (url, init) => {
    expect(url).toBe(path);
    if (init?.method === "POST") return Response.json(row, { status: 201 });
    return ++reads === 1 ? initial : Response.json({ [listKey]: [row] });
  });
  const api = createApiClient({ baseUrl: "", fetch });
  async function observe<TData, TKey extends QueryKey>(options: FetchQueryOptions<TData, Error, TData, TKey>) {
    const observer = new QueryObserver(client, options);
    const unsubscribe = observer.subscribe(() => {});
    try {
      expect(observer.getCurrentResult().isPending).toBe(true);
      expect(reads).toBe(1);
      const input = { name: "Docs", transport: "stdio", command: "mcp" } as const;
      const save = shared
        ? useCreateMCPServerMutation(api, ws).mutateAsync(input)
        : useCreateAgentPrivateMCPMutation(api, ws).mutateAsync({ agentId, input });
      await vi.waitFor(() => expect(reads).toBe(2), { timeout: 500 });
      finishInitial(Response.json({ [listKey]: [] }));
      await save;
      expect(observer.getCurrentResult().data)
        .toMatchObject({ [shared ? "mcpServers" : "privateMCPServers"]: [{ id: serverId }] });
    } finally {
      finishInitial(Response.json({ [listKey]: [] }));
      unsubscribe();
    }
  }
  if (shared) await observe(mcpServersQueryOptions(api, ws));
  else await observe(agentPrivateMCPServersQueryOptions(api, ws, agentId));
});

test("useSmokeTestAgentMutation invalidates chats and agentWorkload in the workspace", async () => {
  const chatsKey = workKeys.chats(ws);
  const workloadKey = workKeys.agentWorkload(ws);
  const otherWsChatsKey = workKeys.chats(other);
  for (const key of [chatsKey, workloadKey, otherWsChatsKey]) client.setQueryData(key, "before");

  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(
    Response.json({ chat_id: "chat-1", run_id: "run-1" }, { status: 201 }),
  );
  const api = createApiClient({ baseUrl: "", fetch });
  const result = await useSmokeTestAgentMutation(api, ws).mutateAsync(agentId);
  expect(result).toEqual({ chatId: "chat-1", runId: "run-1" });
  expect(client.getQueryState(chatsKey)?.isInvalidated).toBe(true);
  expect(client.getQueryState(workloadKey)?.isInvalidated).toBe(true);
  expect(client.getQueryState(otherWsChatsKey)?.isInvalidated).toBe(false);
});
