import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  createApiClient, RuntimeProviderListSchema, runtimeProvidersQueryOptions, useDeleteRuntimeMutation,
  useRefreshRuntimeProvidersMutation, workKeys, type ApiClient,
} from "../index";

const ws = "ws";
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

const providers = {
  checked_at: "2026-11-28T11:30:00Z",
  default_model: "magpie/auto/kimi-k3.1-pro",
  providers: [
    { provider: "magpie", status: "ready", auth_type: "api_key", reason: "", expires_at: null, model_count: 28 },
    { provider: "claude", status: "ready", auth_type: "oauth", expires_at: "2026-12-28T00:00:00Z", model_count: 3 },
    { provider: "openai", status: "not_ready", reason: "credentials_not_configured" },
    { provider: "future", status: "rate_limited", auth_type: "device_code", reason: "", model_count: 0 },
    { provider: "blank", status: "invalid", auth_type: "", reason: null, expires_at: undefined, model_count: null },
  ],
};

test("provider readiness maps to camelCase and folds unknown values", () => {
  expect(RuntimeProviderListSchema.parse(providers)).toEqual({
    checkedAt: "2026-11-28T11:30:00Z",
    defaultModel: "magpie/auto/kimi-k3.1-pro",
    providers: [
      { provider: "magpie", status: "ready", authType: "api_key", reason: "", expiresAt: null, modelCount: 28 },
      { provider: "claude", status: "ready", authType: "oauth", reason: "", expiresAt: "2026-12-28T00:00:00Z", modelCount: 3 },
      { provider: "openai", status: "not_ready", authType: null, reason: "credentials_not_configured", expiresAt: null, modelCount: 0 },
      { provider: "future", status: "unknown", authType: "unknown", reason: "", expiresAt: null, modelCount: 0 },
      { provider: "blank", status: "invalid", authType: null, reason: "", expiresAt: null, modelCount: 0 },
    ],
  });
  expect(RuntimeProviderListSchema.parse({ checked_at: null, providers: null }))
    .toEqual({ checkedAt: null, defaultModel: "", providers: [] });
});

test.each([
  { ...providers, checked_at: "now" },
  { ...providers, providers: [{ provider: "x", status: "ready", model_count: -1 }] },
  { ...providers, providers: [{ provider: "x", status: "ready", expires_at: "tomorrow" }] },
  { ...providers, providers: [{ status: "ready" }] },
])("rejects malformed provider readiness %#", async response => {
  const api = createApiClient({ baseUrl: "", fetch: vi.fn().mockResolvedValue(Response.json(response)) });
  await expect(api.listRuntimeProviders("r")).rejects.toMatchObject({ code: "invalid_response" });
});

test("listRuntimeProviders encodes the runtime and only sends refresh when forced", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async () => Response.json(providers));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "active" });
  await api.listRuntimeProviders("r/1", {}, { workspaceId: ws });
  await api.listRuntimeProviders("r/1", { refresh: false });
  await api.listRuntimeProviders("r/1", { refresh: true });
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    "/api/runtimes/r%2F1/providers", "/api/runtimes/r%2F1/providers", "/api/runtimes/r%2F1/providers?refresh=true",
  ]);
  expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-Workspace-ID")).toBe(ws);
  expect(fetch.mock.calls[0]?.[1]?.method).toBe("GET");
});

test("provider queries share the probe policy and are keyed per runtime", async () => {
  const listRuntimeProviders = vi.fn<ApiClient["listRuntimeProviders"]>()
    .mockResolvedValue(RuntimeProviderListSchema.parse(providers));
  const api = { ...createApiClient({ baseUrl: "" }), listRuntimeProviders };
  const options = runtimeProvidersQueryOptions(api, ws, "r");
  expect(options.staleTime).toBe(60_000);
  expect(options.retry).toBe(false);
  expect(options.queryKey).toEqual(workKeys.runtimeProviders(ws, "r"));
  await client.fetchQuery(options);
  expect(listRuntimeProviders).toHaveBeenCalledWith("r", {}, { workspaceId: ws });
  expect(workKeys.runtimeProviders(ws, "r")).not.toEqual(workKeys.runtimeModels(ws, "r"));
  expect(workKeys.runtimeProviders(ws, "r")).not.toEqual(workKeys.runtimeProviders(ws, "other"));
});

test("refreshing providers forces a probe and writes it into the shared key", async () => {
  const fresh = RuntimeProviderListSchema.parse({ ...providers, providers: [] });
  const listRuntimeProviders = vi.fn<ApiClient["listRuntimeProviders"]>().mockResolvedValue(fresh);
  const api = { ...createApiClient({ baseUrl: "" }), listRuntimeProviders };
  client.setQueryData(workKeys.runtimeProviders(ws, "r"), RuntimeProviderListSchema.parse(providers));
  await useRefreshRuntimeProvidersMutation(api, ws).mutateAsync("r");
  expect(listRuntimeProviders).toHaveBeenCalledWith("r", { refresh: true }, { workspaceId: ws });
  expect(client.getQueryData(workKeys.runtimeProviders(ws, "r"))).toEqual(fresh);
});

test("deleting a runtime drops its cached provider readiness", async () => {
  const deleteRuntime = vi.fn<ApiClient["deleteRuntime"]>().mockResolvedValue({ deletedRuntimeId: "r", unboundAgentIds: [] });
  const api = { ...createApiClient({ baseUrl: "" }), deleteRuntime };
  client.setQueryData(workKeys.runtimeProviders(ws, "r"), "providers");
  client.setQueryData(workKeys.runtimeProviders(ws, "kept"), "providers");
  await useDeleteRuntimeMutation(api, ws).mutateAsync("r");
  expect(client.getQueryData(workKeys.runtimeProviders(ws, "r"))).toBeUndefined();
  expect(client.getQueryData(workKeys.runtimeProviders(ws, "kept"))).toBe("providers");
});
