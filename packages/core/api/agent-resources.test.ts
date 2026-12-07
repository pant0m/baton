import { expect, test, vi } from "vitest";
import {
  AgentSchema, BrowseDirsResponseSchema, GenerateAgentDraftSchema, LocalSkillScanSchema, MCPServerSchema, RuntimeModelListSchema,
  RuntimeSchema,
  SkillImportResultSchema, SkillSummarySchema, createApiClient, type ApiClient,
} from "../index";

const now = "2026-11-27T01:00:00.123456Z";
const dates = { created_at: now, updated_at: now };
const runtime = {
  id: "runtime", workspace_id: "ws", owner_user_id: "owner", machine_id: "machine", machine_name: "Host",
  cli_kind: "pi", cli_version: "1.6.1", max_concurrency: 3, boot_id: "boot", generation: 2,
  last_heartbeat_at: now, online: true, ...dates,
};
const runtimeView = {
  id: "runtime", workspaceId: "ws", ownerUserId: "owner", machineId: "machine", machineName: "Host", reportedMachineName: "Host",
  cliKind: "pi", cliVersion: "1.6.1", maxConcurrency: 3, capabilities: { localWorktree: false, dockerSandbox: false }, bootId: "boot", generation: 2,
  lastHeartbeatAt: now, online: true, createdAt: now, updatedAt: now, sharingMode: "workspace", sharedUserIds: [],
};
const directory = {
  current_path: "/home", parent_path: "", home_path: "/home", truncated: false,
  entries: [{ name: "src", path: "/home/src" }],
};
const directoryView = {
  currentPath: "/home", parentPath: "", homePath: "/home", truncated: false, isGitRepo: false, entries: directory.entries,
};
const candidate = { candidate_id: "opaque", name: "review", description: "", file_count: 2, total_bytes: 91 };
const candidateView = { candidateId: "opaque", name: "review", description: "", fileCount: 2, totalBytes: 91, source: "" };
const model = { id: "auto/flash", provider: "auto", model_id: "flash", name: "Flash", reasoning: true, context_window: 1000 };
const modelView = { id: "auto/flash", provider: "auto", modelId: "flash", name: "Flash", thinkingLevels: [] };
const models = { default_model: "auto/flash", models: [model] };
const modelsView = { defaultModel: "auto/flash", models: [modelView], unavailable: [] };
const agent = {
  id: "agent", workspace_id: "ws", runtime_id: null, name: "Review", description: "", instructions: "Review",
  model: "", thinking_level: "xhigh", env_var_keys: ["TOKEN"], custom_args: [], max_concurrency: 1,
  archived_at: null, created_by: "owner", ...dates,
};
const agentView = {
  id: "agent", workspaceId: "ws", runtimeId: null, name: "Review", avatar: "", description: "", instructions: "Review",
  model: "", thinkingLevel: "xhigh", envVarKeys: ["TOKEN"], customArgs: [], fallbackRoutes: [], maxConcurrency: 1,
  maxRunTokens: null, maxRunCostUsd: null, doomLoopProtection: true, isChiefOfStaff: false, visibility: "workspace",
  toolDetailsVisibility: "everyone", conversationStarters: [], archivedAt: null, createdBy: "owner", createdAt: now, updatedAt: now,
};
const draft = { name: "Review", description: "", instructions: "Review", suggested_skill_ids: ["skill"] };
// An older daemon's draft: the builder fields fall back to their defaults.
const draftView = {
  name: "Review", description: "", instructions: "Review", suggestedSkillIds: ["skill"],
  model: "", visibility: "workspace", conversationStarters: [], reply: "",
};
const starter = { label: "Release", prompt: "Check the next release" };

const summary = {
  id: "skill", workspace_id: "ws", name: "review", description: "Review", source_kind: "github",
  source_url: "https://github.com/example/review", source_ref: "abc", created_by: "owner", ...dates,
};
const summaryView = {
  id: "skill", workspaceId: "ws", name: "review", description: "Review", sourceKind: "github",
  sourceUrl: summary.source_url, sourceRef: "abc", autoBind: false, createdBy: "owner", createdAt: now, updatedAt: now,
};
const file = { id: "file", rel_path: "refs/a + #.md", content: "abc", size_bytes: 3, ...dates };
const fileInput = { relPath: file.rel_path, content: file.content };
const fileView = { id: "file", ...fileInput, sizeBytes: 3, createdAt: now, updatedAt: now };
const skill = { ...summary, content: "# Skill", files: [file] };
const skillView = { ...summaryView, content: "# Skill", files: [fileView] };
const skillBinding = { workspace_id: "ws", agent_id: "agent", skill_id: "skill", enabled: false, ...dates };
const skillBindingView = { workspaceId: "ws", agentId: "agent", skillId: "skill", enabled: false, createdAt: now, updatedAt: now };
const agentSkill = { ...skillBinding, name: "review", description: "Review", source_kind: "github" };
const agentSkillView = { ...skillBindingView, name: "review", description: "Review", sourceKind: "github", autoBind: false };
const importResult = { action: "overwritten", skill };
const importView = { action: "overwritten", skill: skillView };

const metadata = { name: "Docs", description: "", transport: "http", env_keys: [], header_keys: ["Authorization"] };
const metadataView = { name: "Docs", description: "", transport: "http", envKeys: [], headerKeys: ["Authorization"] };
const mcp = { ...metadata, id: "server", assigned_agent_count: 2, ...dates };
const mcpView = {
  allowedAccounts: "team",
  ...metadataView,
  id: "server",
  assignedAgentCount: 2,
  oauthEnabled: false,
  oauthStatus: "none",
  oauthClientId: "",
  oauthAuthUrl: "",
  oauthTokenUrl: "",
  oauthScopes: "",
  oauthExpiresAt: null,
  oauthLastError: "",
  createdAt: now,
  updatedAt: now,
};
const mcpBinding = { ...metadata, mcp_server_id: "server", enabled: false, updated_at: now };
const mcpBindingView = { accountScope: "team", ...metadataView, mcpServerId: "server", enabled: false, updatedAt: now };
const privateMcp = { ...metadata, id: "private", agent_id: "agent", enabled: false, ...dates };
const privateMcpView = { ...metadataView, id: "private", agentId: "agent", enabled: false, createdAt: now, updatedAt: now };

type Endpoint = [
  call: (api: ApiClient) => Promise<unknown>,
  method: string,
  path: string,
  body: unknown,
  response: unknown,
  result: unknown,
];

test.each<Endpoint>([
  [api => api.listRuntimes(), "GET", "/runtimes", undefined, { runtimes: [runtime] }, { runtimes: [runtimeView] }],
  [api => api.browseRuntimeDirs("a/b"), "POST", "/runtimes/a%2Fb/browse-dirs", {}, directory, directoryView],
  [api => api.browseRuntimeDirs("r", "/dir"), "POST", "/runtimes/r/browse-dirs", { path: "/dir" }, directory, directoryView],
  [api => api.listRuntimeLocalSkills("r"), "GET", "/runtimes/r/local-skills", undefined,
    { skills: [candidate, { ...candidate, candidate_id: "c2", source: "claude" }] },
    { skills: [candidateView, { ...candidateView, candidateId: "c2", source: "claude" }] }],
  [api => api.listRuntimeModels("a/b"), "GET", "/runtimes/a%2Fb/models", undefined, models, modelsView],
  [api => api.listRuntimeModels("r", { refresh: false }), "GET", "/runtimes/r/models", undefined, models, modelsView],
  [api => api.listRuntimeModels("r", { refresh: true }, { workspaceId: "ws" }), "GET", "/runtimes/r/models?refresh=true",
    undefined, models, modelsView],
  [api => api.listAgents(), "GET", "/agents", undefined, { agents: [agent] }, { agents: [agentView] }],
  [api => api.listAgents({ includeArchived: false }), "GET", "/agents?include_archived=false", undefined, { agents: [] }, { agents: [] }],
  [api => api.listAgents({ includeArchived: true }), "GET", "/agents?include_archived=true", undefined, { agents: [] }, { agents: [] }],
  [api => api.getAgent("a/b"), "GET", "/agents/a%2Fb", undefined, agent, agentView],
  [api => api.createAgent({ name: "Review", runtimeId: "r", model: "m", description: "", instructions: "Review",
    maxConcurrency: 3, customArgs: ["--arg"], thinkingLevel: "xhigh", envVars: { TOKEN: "keep" } }),
    "POST", "/agents", { name: "Review", runtime_id: "r", model: "m", description: "", instructions: "Review",
      max_concurrency: 3, custom_args: ["--arg"], thinking_level: "xhigh", env_vars: { TOKEN: "keep" } }, agent, agentView],
  [api => api.updateAgent("a", { runtimeId: null, envVars: { TOKEN: null }, customArgs: [] }),
    "PATCH", "/agents/a", { runtime_id: null, env_vars: { TOKEN: null }, custom_args: [] }, agent, agentView],
  [api => api.archiveAgent("a"), "POST", "/agents/a/archive", undefined, { ...agent, archived_at: now }, { ...agentView, archivedAt: now }],
  [api => api.restoreAgent("a"), "POST", "/agents/a/restore", undefined, agent, agentView],
  [api => api.generateAgentDraft({ runtimeId: "r", prompt: "Review" }), "POST", "/agents/generate",
    { runtime_id: "r", prompt: "Review" }, draft, draftView],
  [api => api.generateAgentDraft({ runtimeId: "r", prompt: "Stricter", currentDraft: {
    name: "Edited", description: "", instructions: "Review", suggestedSkillIds: ["s"],
  } }), "POST", "/agents/generate", { runtime_id: "r", prompt: "Stricter", current_draft: {
    name: "Edited", description: "", instructions: "Review", suggested_skill_ids: ["s"],
  } }, draft, draftView],
  [api => api.generateAgentDraft({
    runtimeId: "r", prompt: "Add a release check",
    currentDraft: {
      name: "Edited", description: "", instructions: "Review", suggestedSkillIds: [], model: "auto/flash",
      visibility: "private", conversationStarters: [starter],
    },
    history: [{ role: "user", text: "Draft a reviewer" }, { role: "assistant", text: "Drafted a reviewer." }],
  }), "POST", "/agents/generate", {
    runtime_id: "r", prompt: "Add a release check",
    current_draft: {
      name: "Edited", description: "", instructions: "Review", suggested_skill_ids: [], model: "auto/flash",
      visibility: "private", conversation_starters: [starter],
    },
    history: [{ role: "user", text: "Draft a reviewer" }, { role: "assistant", text: "Drafted a reviewer." }],
  }, { ...draft, model: "auto/flash", visibility: "private", conversation_starters: [starter], reply: "Added a release check." },
  { ...draftView, model: "auto/flash", visibility: "private", conversationStarters: [starter], reply: "Added a release check." }],
  [api => api.generateAgentDraft({
    runtimeId: "r", prompt: "Revise", history: [],
    currentDraft: { name: "Edited", description: "", instructions: "", suggestedSkillIds: [], visibility: "unknown" },
  }), "POST", "/agents/generate", {
    runtime_id: "r", prompt: "Revise", current_draft: { name: "Edited", description: "", instructions: "", suggested_skill_ids: [] },
  }, draft, draftView],
  [api => api.listSkills(), "GET", "/skills", undefined, { skills: [summary] }, { skills: [summaryView] }],
  [api => api.getSkill("s"), "GET", "/skills/s", undefined, skill, skillView],
  [api => api.createSkill({ name: "review", description: "Review", content: "# Skill", autoBind: true, files: [fileInput] }),
    "POST", "/skills", { name: "review", description: "Review", content: "# Skill", auto_bind: true,
      files: [{ rel_path: file.rel_path, content: "abc" }] }, { ...skill, auto_bind: true }, { ...skillView, autoBind: true }],
  [api => api.updateSkill("s", { description: "", autoBind: true }), "PATCH", "/skills/s", { description: "", auto_bind: true },
    { ...skill, auto_bind: true }, { ...skillView, autoBind: true }],
  [api => api.deleteSkill("s"), "DELETE", "/skills/s", undefined, undefined, undefined],
  [api => api.upsertSkillFile("s", { ...fileInput, content: "" }), "PUT", "/skills/s/files",
    { rel_path: file.rel_path, content: "" }, file, fileView],
  [api => api.upsertSkillFile("s", { ...fileInput, createOnly: true }), "PUT", "/skills/s/files",
    { rel_path: file.rel_path, content: file.content, create_only: true }, file, fileView],
  [api => api.upsertSkillFile("s", { ...fileInput, createOnly: false }), "PUT", "/skills/s/files",
    { rel_path: file.rel_path, content: file.content }, file, fileView],
  [api => api.deleteSkillFile("s", file.rel_path), "DELETE", "/skills/s/files?path=refs%2Fa%20%2B%20%23.md", undefined, undefined, undefined],
  [api => api.importSkillGitHub({ url: summary.source_url, onConflict: "skip" }), "POST", "/skills/import/github",
    { url: summary.source_url, on_conflict: "skip" }, { action: "skipped", existing_id: "skill" }, { action: "skipped", existingId: "skill" }],
  [api => api.importSkillRuntime({ runtimeId: "r", candidateId: "opaque", onConflict: "overwrite" }), "POST", "/skills/import/runtime",
    { runtime_id: "r", candidate_id: "opaque", on_conflict: "overwrite" }, importResult, importView],
  [api => api.refreshSkill("s"), "POST", "/skills/s/refresh", undefined, skill, skillView],
  [api => api.listAgentSkills("a"), "GET", "/agents/a/skills", undefined,
    { skills: [agentSkill, { ...agentSkill, skill_id: "skill-2", auto_bind: true }] },
    { skills: [agentSkillView, { ...agentSkillView, skillId: "skill-2", autoBind: true }] }],
  [api => api.bindAgentSkill("a", "s", false), "PUT", "/agents/a/skills/s", { enabled: false }, skillBinding, skillBindingView],
  [api => api.unbindAgentSkill("a", "s"), "DELETE", "/agents/a/skills/s", undefined, undefined, undefined],
  [api => api.listMCPServers(), "GET", "/mcp-servers", undefined, { mcp_servers: [mcp] }, { mcpServers: [mcpView] }],
  [api => api.createMCPServer({ name: "Docs", transport: "stdio", command: "mcp", args: [], cwd: "/src",
    env: { TOKEN: "new" } }), "POST", "/mcp-servers",
    { name: "Docs", transport: "stdio", command: "mcp", args: [], cwd: "/src", env: { TOKEN: "new" } }, mcp, mcpView],
  [api => api.createMCPServer({ name: "Events", transport: "sse", url: "https://example.test/sse",
    headers: { Authorization: "Bearer x" } }), "POST", "/mcp-servers",
    { name: "Events", transport: "sse", url: "https://example.test/sse", headers: { Authorization: "Bearer x" } },
    { ...mcp, transport: "sse" }, { ...mcpView, transport: "sse" }],
  [api => api.updateMCPServer("s", { url: "https://example.test", headers: { Authorization: null } }),
    "PATCH", "/mcp-servers/s", { url: "https://example.test", headers: { Authorization: null } }, mcp, mcpView],
  [api => api.deleteMCPServer("s"), "DELETE", "/mcp-servers/s", undefined, undefined, undefined],
  [api => api.listAgentMCPServers("a"), "GET", "/agents/a/mcp-servers", undefined, { mcp_servers: [mcpBinding] },
    { mcpServers: [mcpBindingView] }],
  [api => api.bindAgentMCP("a", "s", false), "PUT", "/agents/a/mcp-servers/s", { enabled: false }, mcpBinding, mcpBindingView],
  [api => api.unbindAgentMCP("a", "s"), "DELETE", "/agents/a/mcp-servers/s", undefined, undefined, undefined],
  [api => api.listAgentPrivateMCPServers("a"), "GET", "/agents/a/private-mcp-servers", undefined,
    { private_mcp_servers: [privateMcp] }, { privateMCPServers: [privateMcpView] }],
  [api => api.createAgentPrivateMCP("a", { name: "Docs", transport: "http", url: "https://example.test", enabled: false }),
    "POST", "/agents/a/private-mcp-servers", { name: "Docs", transport: "http", url: "https://example.test", enabled: false },
    privateMcp, privateMcpView],
  [api => api.updateAgentPrivateMCP("a", "p", { enabled: false }), "PATCH", "/agents/a/private-mcp-servers/p",
    { enabled: false }, privateMcp, privateMcpView],
  [api => api.deleteAgentPrivateMCP("a", "p"), "DELETE", "/agents/a/private-mcp-servers/p", undefined, undefined, undefined],
])("parses boundary case %#", async (call, method, path, body, response, result) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(response === undefined
    ? new Response(null, { status: 204 }) : Response.json(response));
  const api = createApiClient({ baseUrl: "https://baton.test/", fetch, getWorkspaceId: () => "ws", getCsrfToken: () => "csrf" });
  await expect(call(api)).resolves.toEqual(result);
  expect(fetch).toHaveBeenCalledOnce();
  const [url, init] = fetch.mock.calls[0] ?? [];
  expect(url).toBe(`https://baton.test/api${path}`);
  expect(init).toMatchObject({ method, credentials: "include", redirect: "error" });
  const headers = new Headers(init?.headers);
  expect(headers.get("X-Workspace-ID")).toBe("ws");
  expect(headers.get("X-CSRF-Token")).toBe(method === "GET" ? null : "csrf");
  expect(headers.get("Content-Type")).toBe(body === undefined ? null : "application/json");
  const actualBody = init?.body;
  expect(typeof actualBody === "string" ? JSON.parse(actualBody) : actualBody).toEqual(body);
});

test("multipart archive and paired files carry workspace and CSRF headers and let fetch set the boundary", async () => {
  const uploads: Request[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async (url, init) => {
    uploads.push(new Request(url, init));
    return Response.json(importResult, { status: 201 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "ws", getCsrfToken: () => "csrf" });
  await expect(api.importSkillUpload({ archive: new File(["zip"], "skill.zip"), name: "review", onConflict: "overwrite" }))
    .resolves.toEqual(importView);
  await expect(api.importSkillUpload({
    files: [
      { file: new File(["content"], "SKILL.md"), relPath: "SKILL.md" },
      { file: new File(["support"], "a.md"), relPath: "guide/a.md" },
    ],
    description: "Review",
  })).resolves.toEqual(importView);
  for (const request of uploads) {
    expect(request.method).toBe("POST");
    expect(request.url).toBe("https://baton.test/api/skills/import/upload");
    expect(request.headers.get("X-Workspace-ID")).toBe("ws");
    expect(request.headers.get("X-CSRF-Token")).toBe("csrf");
    expect(request.headers.get("Content-Type")).toMatch(/^multipart\/form-data; boundary=/);
  }
  const [archiveRequest, filesRequest] = uploads;
  if (!archiveRequest || !filesRequest) throw new Error("Expected both multipart requests");
  const archive = await archiveRequest.formData();
  const archiveFile = archive.get("archive");
  expect(archiveFile).toMatchObject({ name: "skill.zip" });
  expect(archiveFile instanceof File && await archiveFile.text()).toBe("zip");
  expect(archive.get("name")).toBe("review");
  expect(archive.get("on_conflict")).toBe("overwrite");
  expect(archive.has("files")).toBe(false);
  const files = await filesRequest.formData();
  expect(files.getAll("paths")).toEqual(["SKILL.md", "guide/a.md"]);
  expect(files.getAll("files")).toMatchObject([{ name: "SKILL.md" }, { name: "a.md" }]);
  expect(files.get("description")).toBe("Review");
  expect(files.has("archive")).toBe(false);
});

test("normalizes enum and optional values while discarding write-only data", () => {
  expect(AgentSchema.parse({ ...agent, thinking_level: "new", custom_args: null, env_vars: { TOKEN: "secret" } }))
    .toEqual({ ...agentView, thinkingLevel: "unknown" });
  expect(MCPServerSchema.parse({ ...mcp, transport: "future", command: "mcp", args: ["secret"], cwd: "/secret",
    env: { TOKEN: "secret" }, url: "https://secret.test", headers: { Authorization: "secret" } }))
    .toEqual({ ...mcpView, transport: "unknown" });
  expect(SkillSummarySchema.parse({ ...summary, source_kind: "future" })).toEqual({ ...summaryView, sourceKind: "unknown" });
  expect(SkillImportResultSchema.parse({ action: "skipped", existing_id: "skill" })).toEqual({ action: "skipped", existingId: "skill" });
  expect(SkillImportResultSchema.parse({ action: "future", skill })).toEqual({ action: "unknown", skill: skillView });
  expect(RuntimeSchema.parse({ ...runtime, cli_kind: "another-adapter", daemon_secret_hash: "secret" }))
    .toEqual({ ...runtimeView, cliKind: "another-adapter" });
  expect(BrowseDirsResponseSchema.parse({ ...directory, entries: null })).toEqual({ ...directoryView, entries: [] });
  expect(LocalSkillScanSchema.parse({ skills: null })).toEqual({ skills: [] });
  expect(RuntimeModelListSchema.parse({ models: null })).toEqual({ defaultModel: "", models: [], unavailable: [] });
  expect(RuntimeModelListSchema.parse({ models: [{ id: "custom" }] }))
    .toEqual({ defaultModel: "", models: [{ id: "custom", provider: "", modelId: "", name: "", thinkingLevels: [] }], unavailable: [] });
  expect(GenerateAgentDraftSchema.parse({ ...draft, suggested_skill_ids: null }))
    .toEqual({ ...draftView, suggestedSkillIds: [] });
  expect(GenerateAgentDraftSchema.parse({ ...draft, visibility: "team", conversation_starters: null }))
    .toEqual({ ...draftView, visibility: "unknown" });
});

test.each([
  [api => api.browseRuntimeDirs("r"), { ...directory, entries: undefined }],
  [api => api.listRuntimeLocalSkills("r"), { candidates: [] }],
  [api => api.listRuntimeModels("r"), { models: [{ name: "No id" }] }],
  [api => api.listRuntimeModels("r"), { default_model: "m" }],
  [api => api.generateAgentDraft({ runtimeId: "r", prompt: "Review" }), { ...draft, suggested_skill_ids: undefined }],
  [api => api.generateAgentDraft({ runtimeId: "r", prompt: "Review" }), { ...draft, conversation_starters: [{ label: "Release" }] }],
  ...["created", "renamed", "overwritten", "skipped", "future"].map(action =>
    [(api: ApiClient) => api.importSkillGitHub({ url: summary.source_url }), { action }] as const),
  [api => api.listRuntimes(), { runtimes: [{ ...runtime, online: "yes" }] }],
  [api => api.listAgents(), []],
  [api => api.getSkill("s"), { ...skill, files: [{ ...file, size_bytes: -5 }] }],
  [api => api.listMCPServers(), { servers: [mcp] }],
] satisfies Array<readonly [(api: ApiClient) => Promise<unknown>, unknown]>)("rejects malformed success responses", async (call, response) => {
  const api = createApiClient({ baseUrl: "", fetch: vi.fn().mockResolvedValue(Response.json(response)) });
  await expect(call(api)).rejects.toMatchObject({ status: 200, code: "invalid_response" });
});

test.each([
  [409, { code: "skill_name_conflict", message: "A skill already uses this name", existing_id: "skill" },
    { details: { existingId: "skill" } }],
  [400, { code: "validation", message: "Invalid selection", field: "runtime_id" }, { field: "runtime_id" }],
  [409, { code: "runtime_offline", message: "Runtime is offline" }, {}],
  [409, { code: "agent_already_archived", message: "Already archived" }, {}],
  [409, { code: "mcp_name_conflict", message: "This name is used" }, {}],
  [413, { code: "file_too_large", message: "Upload exceeds the limit" }, {}],
])("preserves error envelope %s %j", async (status, error, details) => {
  const api = createApiClient({
    baseUrl: "", fetch: vi.fn().mockResolvedValue(Response.json({ error }, { status })),
  });
  await expect(api.importSkillRuntime({ runtimeId: "r", candidateId: "opaque" })).rejects
    .toMatchObject({ status, code: error.code, message: error.message, ...details });
});

test.each([
  [api => api.createSkill({ name: "", description: "Review", content: "# Skill" }), "name"],
  [api => api.createSkill({ name: "review", description: "  ", content: "# Skill" }), "description"],
  // @ts-expect-error Exercise runtime validation for untyped callers.
  [api => api.createMCPServer({ name: "Docs", transport: "stdio" }), "command"],
  // @ts-expect-error Exercise runtime validation for untyped callers.
  [api => api.createMCPServer({ name: "Docs", transport: "http" }), "url"],
  // @ts-expect-error Exercise runtime validation for untyped callers.
  [api => api.createMCPServer({ name: "Docs", transport: "sse" }), "url"],
  [api => api.createAgentPrivateMCP("a", { name: "Docs", transport: "stdio", command: "" }), "command"],
  [api => api.createAgentPrivateMCP("a", { name: "Docs", transport: "http", url: "  " }), "url"],
  [api => api.createAgentPrivateMCP("a", { name: "Docs", transport: "sse", url: "  " }), "url"],
  // @ts-expect-error Exercise runtime validation for untyped callers.
  [api => api.createMCPServer({ name: "Docs", transport: "stdio", command: "mcp", url: "https://example.test" }), "url"],
  // @ts-expect-error Exercise runtime validation for untyped callers.
  [api => api.createAgentPrivateMCP("a", { name: "Docs", transport: "http", url: "https://example.test", args: [] }), "args"],
  // @ts-expect-error Exercise runtime validation for untyped callers.
  [api => api.createAgentPrivateMCP("a", { name: "Docs", transport: "sse", url: "https://example.test", command: "mcp" }), "command"],
] satisfies Array<[(api: ApiClient) => Promise<unknown>, string]>)("rejects invalid create input before fetch %#", async (call, field) => {
  const fetch = vi.fn<typeof globalThis.fetch>();
  const api = createApiClient({ baseUrl: "", fetch });
  await expect(call(api)).rejects.toMatchObject({ status: 400, code: "validation", field });
  expect(fetch).not.toHaveBeenCalled();
});
