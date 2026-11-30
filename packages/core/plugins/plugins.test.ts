// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  AgentPluginSchema,
  agentPluginsQueryOptions,
  createApiClient,
  pluginCatalogQueryOptions,
  PluginFileSchema,
  PluginSchema,
  pluginsQueryOptions,
  PluginTemplateSchema,
  useCreatePluginMutation,
  useDeletePluginMutation,
  useInstallPluginTemplateMutation,
  useRemoveAgentPluginMutation,
  useSetAgentPluginMutation,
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
    enabled: true,
    autoBind: true,
    manifestJson: { name: "harness-core", version: "1.0.0" },
    hooksJson: { PreComplete: [] },
    mcpJson: {},
    fileCount: 3,
    createdBy: "user-1",
    createdAt: now,
    updatedAt: now,
  });

  expect(PluginTemplateSchema.parse(wireTemplate)).toEqual({
    key: "harness-core",
    name: "Harness Core",
    version: "1.0.0",
    description: "Verification & review pack",
    category: "harness",
    skillCount: 2,
    hookCount: 1,
    mcpCount: 1,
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
