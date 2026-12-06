// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  AgentPluginSchema,
  agentPluginsQueryOptions,
  createApiClient,
  GitPluginPreviewSchema,
  pluginCatalogQueryOptions,
  pluginQueryOptions,
  PluginFileSchema,
  PluginSchema,
  PluginSummarySchema,
  pluginsQueryOptions,
  PluginTemplateSchema,
  useCreatePluginMutation,
  useDeletePluginMutation,
  useInstallGitPluginMutation,
  useInstallPluginTemplateMutation,
  usePreviewGitPluginMutation,
  useRemoveAgentPluginMutation,
  useSetAgentPluginMutation,
  useSyncGitPluginMutation,
  useUpdatePluginMutation,
  workKeys,
} from "../index";

const now = "2026-11-30T16:00:00Z";
const ws = "ws-1";

const wirePlugin = {
  id: "plg/1",
  workspace_id: ws,
  name: "harness-core",
  version: "1.0.0",
  description: "Built-in harness pack",
  source_kind: "template",
  template_key: "harness-core",
  enabled: true,
  auto_bind: true,
  manifest_json: { name: "harness-core", version: "1.0.0" },
  hooks_json: "{\"PreComplete\":[]}",
  mcp_json: null,
  file_count: 3,
  skill_count: 1,
  created_by: "user-1",
  created_at: now,
  updated_at: now,
};

const wireTemplate = {
  key: "harness-core",
  name: "Harness Core",
  version: "1.0.0",
  description: "Verification & review pack",
  category: "harness",
  skill_count: 2,
  hook_count: 1,
  mcp_count: 1,
};

const wireAgentPlugin = {
  plugin_id: "plg/1",
  name: "harness-core",
  version: "1.0.0",
  description: "Built-in harness pack",
  enabled: true,
  template_key: "harness-core",
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async (importOriginal) => ({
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

test("plugin schemas map snake_case fields, JSON objects/strings, and defaults", () => {
  expect(PluginFileSchema.parse({ rel_path: "skills/review/SKILL.md", content: "# Review", size_bytes: 8 })).toEqual({
    relPath: "skills/review/SKILL.md",
    content: "# Review",
    sizeBytes: 8,
  });

  expect(PluginSchema.parse(wirePlugin)).toEqual({
    id: "plg/1",
    workspaceId: ws,
    name: "harness-core",
    version: "1.0.0",
    description: "Built-in harness pack",
    sourceKind: "template",
    templateKey: "harness-core",
    sourceUrl: "",
    sourceRef: "",
    sourceSubpath: "",
    sourceCommitSha: "",
    enabled: true,
    autoBind: true,
    manifestJson: { name: "harness-core", version: "1.0.0" },
    hooksJson: { PreComplete: [] },
    mcpJson: {},
    fileCount: 3,
    skillCount: 1,
    createdBy: "user-1",
    createdAt: now,
    updatedAt: now,
  });

  expect(PluginSummarySchema.parse({
    ...wirePlugin,
    source_kind: "git",
    source_url: "https://github.com/acme/plugin-repo",
    source_ref: "main",
    source_subpath: "plugins/review",
    source_commit_sha: "abc1234",
  })).toMatchObject({
    sourceKind: "git",
    sourceUrl: "https://github.com/acme/plugin-repo",
    sourceRef: "main",
    sourceSubpath: "plugins/review",
    sourceCommitSha: "abc1234",
  });

  expect(GitPluginPreviewSchema.parse({
    name: "git-review",
    version: "0.2.0",
    description: "Git plugin pack",
    source_url: "https://github.com/acme/plugin-repo",
    source_ref: "main",
    source_subpath: "plugins/review",
    source_commit_sha: "deadbeef",
    skill_count: 2,
    hook_count: 1,
    mcp_count: 1,
    mcp_servers: [{ name: "docs", transport: "http", command_or_url: "https://docs.example/mcp" }],
    requires_mcp_trust: true,
    files: [{ rel_path: "skills/review/SKILL.md", size_bytes: 128 }],
  })).toEqual({
    name: "git-review",
    version: "0.2.0",
    description: "Git plugin pack",
    sourceUrl: "https://github.com/acme/plugin-repo",
    sourceRef: "main",
    sourceSubpath: "plugins/review",
    sourceCommitSha: "deadbeef",
    skillCount: 2,
    hookCount: 1,
    hooksJson: {},
    mcpCount: 1,
    mcpServers: [{ name: "docs", transport: "http", commandOrUrl: "https://docs.example/mcp" }],
    requiresMcpTrust: true,
    pageWarnings: [],
    files: [{ relPath: "skills/review/SKILL.md", sizeBytes: 128 }],
  });

  expect(PluginTemplateSchema.parse(wireTemplate)).toEqual({
    key: "harness-core",
    name: "Harness Core",
    version: "1.0.0",
    description: "Verification & review pack",
    category: "harness",
    skillCount: 2,
    hookCount: 1,
    hooksJson: {},
    mcpCount: 1,
    localized: {},
  });

  expect(AgentPluginSchema.parse(wireAgentPlugin)).toEqual({
    pluginId: "plg/1",
    name: "harness-core",
    version: "1.0.0",
    description: "Built-in harness pack",
    enabled: true,
    templateKey: "harness-core",
  });
});

test("plugin queries and mutations send expected requests and invalidate plugin caches", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/plugins") && method === "GET") return Response.json({ plugins: [wirePlugin] });
    if (url.endsWith("/api/plugins/catalog") && method === "GET") return Response.json({ templates: [wireTemplate] });
    if (url.endsWith("/api/plugins/install-template") && method === "POST") return Response.json({ plugin: wirePlugin });
    if (url.endsWith("/api/plugins") && method === "POST") return Response.json(wirePlugin);
    if (url.endsWith("/api/plugins/plg%2F1") && method === "GET") {
      return Response.json({ ...wirePlugin, files: [{ rel_path: "baton-ui.json", content: "{}", size_bytes: 2 }] });
    }
    if (url.endsWith("/api/plugins/preview-ui") && method === "POST") {
      return Response.json({ error: { code: "validation", field: "baton-ui.json", message: "invalid JSON at line 3, column 13: x",
        details: { reason: "invalid_json", line: 3, column: 13 } } }, { status: 400 });
    }
    if (url.endsWith("/api/plugins/plg%2F1") && method === "PATCH") return Response.json({ plugin: { ...wirePlugin, enabled: false } });
    if (url.endsWith("/api/plugins/plg%2F1") && method === "DELETE") return new Response(null, { status: 204 });
    if (url.endsWith("/api/agents/agent-1/plugins") && method === "GET") return Response.json({ plugins: [wireAgentPlugin] });
    if (url.endsWith("/api/agents/agent-1/plugins/plg%2F1") && method === "PUT") return Response.json({ ...wireAgentPlugin, enabled: false });
    if (url.endsWith("/api/agents/agent-1/plugins/plg%2F1") && method === "DELETE") return new Response(null, { status: 204 });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(client.fetchQuery(pluginsQueryOptions(api, ws))).resolves.toMatchObject({ plugins: [{ id: "plg/1" }] });
  await expect(client.fetchQuery(pluginCatalogQueryOptions(api, ws))).resolves.toMatchObject({ templates: [{ key: "harness-core" }] });
  await expect(client.fetchQuery(agentPluginsQueryOptions(api, ws, "agent-1"))).resolves.toMatchObject({ plugins: [{ pluginId: "plg/1" }] });
  const detail = pluginQueryOptions(api, ws, "plg/1");
  expect(detail.queryKey.slice(0, workKeys.plugins(ws).length)).toEqual([...workKeys.plugins(ws)]);
  await expect(client.fetchQuery(detail)).resolves.toMatchObject({ files: [{ relPath: "baton-ui.json", content: "{}" }] });
  await expect(api.previewPluginUI({ content: "{" })).rejects.toMatchObject({
    code: "validation", field: "baton-ui.json", details: { reason: "invalid_json", params: { line: 3, column: 13 } },
  });

  const seed = () => {
    client.setQueryData(workKeys.plugins(ws), { plugins: [] });
    client.setQueryData(workKeys.agentPlugins(ws, "agent-1"), { plugins: [] });
  };

  seed();
  await useInstallPluginTemplateMutation(api, ws).mutateAsync({ templateKey: "harness-core", autoBind: true });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/plugins/install-template",
    method: "POST",
    body: { template_key: "harness-core", auto_bind: true },
  });
  expect(client.getQueryState(workKeys.plugins(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.agentPlugins(ws, "agent-1"))?.isInvalidated).toBe(true);

  seed();
  await useCreatePluginMutation(api, ws).mutateAsync({
    name: "custom",
    autoBind: false,
    files: [{ relPath: "README.md", content: "hi" }],
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/plugins",
    method: "POST",
    body: { name: "custom", auto_bind: false, files: [{ rel_path: "README.md", content: "hi" }] },
  });

  seed();
  await useUpdatePluginMutation(api, ws).mutateAsync({ id: "plg/1", input: { enabled: false } });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/plugins/plg%2F1",
    method: "PATCH",
    body: { enabled: false },
  });

  seed();
  await useDeletePluginMutation(api, ws).mutateAsync("plg/1");
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/plugins/plg%2F1", method: "DELETE" });

  seed();
  await useSetAgentPluginMutation(api, ws).mutateAsync({ agentId: "agent-1", pluginId: "plg/1", enabled: false });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/agents/agent-1/plugins/plg%2F1",
    method: "PUT",
    body: { enabled: false },
  });
  expect(client.getQueryState(workKeys.agentPlugins(ws, "agent-1"))?.isInvalidated).toBe(true);

  seed();
  await useRemoveAgentPluginMutation(api, ws).mutateAsync({ agentId: "agent-1", pluginId: "plg/1" });
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/agents/agent-1/plugins/plg%2F1", method: "DELETE" });
  expect(client.getQueryState(workKeys.agentPlugins(ws, "agent-1"))?.isInvalidated).toBe(true);
});

test("git plugin preview, install, and sync mutations send expected payloads and invalidate plugin caches", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const gitPlugin = {
    ...wirePlugin,
    source_kind: "git",
    source_url: "https://github.com/acme/pack",
    source_ref: "v1.0.0",
    source_subpath: "",
    source_commit_sha: "abcdef12",
  };
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/plugins/preview-git") && method === "POST") {
      return Response.json({
        name: "pack",
        version: "1.0.0",
        description: "From Git",
        source_url: "https://github.com/acme/pack",
        source_ref: "v1.0.0",
        source_subpath: "",
        source_commit_sha: "abcdef12",
        skill_count: 1,
        hook_count: 0,
        mcp_count: 1,
        mcp_servers: [{ name: "repo", transport: "stdio", command_or_url: "npx -y repo-mcp" }],
        requires_mcp_trust: true,
        files: [{ rel_path: "SKILL.md", size_bytes: 64 }],
      });
    }
    if (url.endsWith("/api/plugins/install-git") && method === "POST") {
      return Response.json(gitPlugin, { status: 201 });
    }
    if (url.endsWith("/api/plugins/plg%2F1/sync-git") && method === "POST") {
      return Response.json({ ...gitPlugin, source_commit_sha: "99999999" });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  client.setQueryData(workKeys.plugins(ws), { plugins: [] });
  const preview = await usePreviewGitPluginMutation(api, ws).mutateAsync({
    url: "https://github.com/acme/pack",
    ref: "v1.0.0",
  });
  expect(preview.requiresMcpTrust).toBe(true);
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/plugins/preview-git",
    method: "POST",
    body: { url: "https://github.com/acme/pack", ref: "v1.0.0" },
  });
  expect(client.getQueryState(workKeys.plugins(ws))?.isInvalidated).toBe(false);

  const installed = await useInstallGitPluginMutation(api, ws).mutateAsync({
    url: "https://github.com/acme/pack",
    ref: "v1.0.0",
    trustMcp: true,
    expectedCommitSha: "abcdef12",
    autoBind: true,
    enabled: true,
  });
  expect(installed.sourceCommitSha).toBe("abcdef12");
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/plugins/install-git",
    method: "POST",
    body: {
      url: "https://github.com/acme/pack",
      ref: "v1.0.0",
      trust_mcp: true,
      expected_commit_sha: "abcdef12",
      auto_bind: true,
      enabled: true,
    },
  });
  expect(client.getQueryState(workKeys.plugins(ws))?.isInvalidated).toBe(true);

  client.setQueryData(workKeys.plugins(ws), { plugins: [installed] });
  const synced = await useSyncGitPluginMutation(api, ws).mutateAsync({
    id: "plg/1",
    trustMcp: true,
    expectedCommitSha: "99999999",
  });
  expect(synced.sourceCommitSha).toBe("99999999");
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/plugins/plg%2F1/sync-git",
    method: "POST",
    body: { trust_mcp: true, expected_commit_sha: "99999999" },
  });
  expect(client.getQueryState(workKeys.plugins(ws))?.isInvalidated).toBe(true);
});
