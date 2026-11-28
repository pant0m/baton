import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  createApiClient, UsageBudgetSchema, usageBudgetQueryOptions, useUpdateUsageBudgetMutation, workKeys, type ApiClient,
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

const current = { scope: "issue", total_tokens: 1250000, cost_usd: 12.5, cost_reported_rows: 8, cost_total_rows: 10 };
const budget = {
  configured: true, period: "30d", token_limit: 5000000, cost_usd_limit: 50, updated_at: "2026-11-28T11:30:00Z", current,
};
const budgetView = {
  configured: true, period: "30d", tokenLimit: 5000000, costUsdLimit: 50, updatedAt: "2026-11-28T11:30:00Z",
  current: { scope: "issue", totalTokens: 1250000, costUsd: 12.5, costReportedRows: 8, costTotalRows: 10 },
};

test("usage budget maps the wire shape to camelCase and keeps null limits", () => {
  expect(UsageBudgetSchema.parse(budget)).toEqual(budgetView);
  expect(UsageBudgetSchema.parse({
    configured: false, period: "7d", token_limit: null, cost_usd_limit: null, updated_at: null,
    current: { ...current, cost_usd: null, cost_reported_rows: 0 },
  })).toEqual({
    configured: false, period: "7d", tokenLimit: null, costUsdLimit: null, updatedAt: null,
    current: { scope: "issue", totalTokens: 1250000, costUsd: null, costReportedRows: 0, costTotalRows: 10 },
  });
});

test.each([
  { ...budget, period: "all" },
  { ...budget, token_limit: 1.5 },
  { ...budget, token_limit: -1 },
  { ...budget, cost_usd_limit: "50" },
  { ...budget, updated_at: "yesterday" },
  { ...budget, current: { ...current, total_tokens: -1 } },
  { ...budget, current: { ...current, scope: "everyone" } },
  { ...budget, current: undefined },
])("rejects a malformed usage budget %#", async response => {
  const api = createApiClient({ baseUrl: "", fetch: vi.fn().mockResolvedValue(Response.json(response)) });
  await expect(api.getUsageBudget()).rejects.toMatchObject({ code: "invalid_response" });
});

test("getUsageBudget reads the workspace budget", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json(budget));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "active" });
  await expect(api.getUsageBudget({ workspaceId: ws })).resolves.toEqual(budgetView);
  const [url, init] = fetch.mock.calls[0] ?? [];
  expect(url).toBe("/api/usage/budget");
  expect(init?.method).toBe("GET");
  expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe(ws);
});

test("updateUsageBudget sends a snake_case PUT with CSRF, including cleared limits", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(
    Response.json({ ...budget, period: "7d", cost_usd_limit: null }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "active", getCsrfToken: () => "csrf" });
  await expect(api.updateUsageBudget({ period: "7d", tokenLimit: 5000000, costUsdLimit: null }, { workspaceId: ws }))
    .resolves.toMatchObject({ period: "7d", tokenLimit: 5000000, costUsdLimit: null });
  const [url, init] = fetch.mock.calls[0] ?? [];
  expect(url).toBe("/api/usage/budget");
  expect(init?.method).toBe("PUT");
  expect(JSON.parse(String(init?.body))).toEqual({ period: "7d", token_limit: 5000000, cost_usd_limit: null });
  const headers = new Headers(init?.headers);
  expect(headers.get("X-Workspace-ID")).toBe(ws);
  expect(headers.get("X-CSRF-Token")).toBe("csrf");
  expect(headers.get("Content-Type")).toBe("application/json");
});

test("updateUsageBudget surfaces permission errors", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(
    Response.json({ error: { code: "forbidden", message: "forbidden" } }, { status: 403 }));
  const api = createApiClient({ baseUrl: "", fetch });
  await expect(api.updateUsageBudget({ period: "30d", tokenLimit: null, costUsdLimit: 1 }))
    .rejects.toMatchObject({ status: 403, code: "forbidden" });
});

test("the budget query is keyed per workspace under usage", async () => {
  const getUsageBudget = vi.fn<ApiClient["getUsageBudget"]>().mockResolvedValue(UsageBudgetSchema.parse(budget));
  const api = { ...createApiClient({ baseUrl: "" }), getUsageBudget };
  await expect(client.fetchQuery(usageBudgetQueryOptions(api, ws))).resolves.toEqual(budgetView);
  expect(getUsageBudget.mock.calls[0]?.[0]?.workspaceId).toBe(ws);
  expect(workKeys.usageBudget(ws)).toEqual(["ws", ws, "usage", "budget"]);
  expect(workKeys.usageBudget(ws)).not.toEqual(workKeys.usageBudget("other"));
});

test("saving a budget writes the response into the cache and re-reads it", async () => {
  const saved = UsageBudgetSchema.parse({ ...budget, period: "7d" });
  const updateUsageBudget = vi.fn<ApiClient["updateUsageBudget"]>().mockResolvedValue(saved);
  const api = { ...createApiClient({ baseUrl: "" }), updateUsageBudget };
  client.setQueryData(workKeys.usageBudget(ws), UsageBudgetSchema.parse(budget));
  client.setQueryData(workKeys.usageBudget("other"), "kept");
  const input = { period: "7d", tokenLimit: 5000000, costUsdLimit: 50 } as const;
  await useUpdateUsageBudgetMutation(api, ws).mutateAsync(input);
  expect(updateUsageBudget).toHaveBeenCalledWith(input, { workspaceId: ws });
  expect(client.getQueryData(workKeys.usageBudget(ws))).toEqual(saved);
  expect(client.getQueryState(workKeys.usageBudget(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.usageBudget("other"))?.isInvalidated).toBe(false);
});
