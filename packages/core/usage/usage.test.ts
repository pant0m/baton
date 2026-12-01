import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  createApiClient, DeleteRuntimeResultSchema, UsageSummarySchema, usageSummaryQueryOptions,
  useDeleteRuntimeMutation, workKeys, type ApiClient,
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

const totals = {
  run_count: 12, completed_runs: 10, failed_runs: 1, cancelled_runs: 1,
  input_tokens: 15000, output_tokens: 4200, cache_read_tokens: 8000, cache_write_tokens: 500,
  total_tokens: 27700, cost_usd: 0.1234, cost_reported_rows: 10, cost_total_rows: 12,
};
const summary = {
  range: "30d", scope: "issue", totals,
  daily: [{ date: "2026-11-28", run_count: 3, total_tokens: 9200, cost_usd: 0.0412 }],
  by_model: [{
    provider: "openai", model: "gpt-5", run_count: 8, input_tokens: 10000, output_tokens: 3000,
    cache_read_tokens: 5000, cache_write_tokens: 0, total_tokens: 18000, cost_usd: 0.0912,
    cost_reported_rows: 8, cost_total_rows: 8,
  }],
  by_agent: [{
    agent_id: "agent-1", run_count: 8, completed_runs: 7, failed_runs: 1, total_tokens: 18000,
    cost_usd: null, cost_reported_rows: 0, cost_total_rows: 8,
  }],
};
const summaryView = {
  range: "30d", scope: "issue",
  totals: {
    runCount: 12, completedRuns: 10, failedRuns: 1, cancelledRuns: 1,
    inputTokens: 15000, outputTokens: 4200, cacheReadTokens: 8000, cacheWriteTokens: 500,
    totalTokens: 27700, durationMs: 0, costUsd: 0.1234, costReportedRows: 10, costTotalRows: 12,
  },
  daily: [{
    date: "2026-11-28", runCount: 3, totalTokens: 9200,
    inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, durationMs: 0,
    costUsd: 0.0412,
  }],
  byModel: [{
    provider: "openai", model: "gpt-5", runCount: 8, inputTokens: 10000, outputTokens: 3000,
    cacheReadTokens: 5000, cacheWriteTokens: 0, totalTokens: 18000, durationMs: 0, costUsd: 0.0912,
    costReportedRows: 8, costTotalRows: 8,
  }],
  byAgent: [{
    agentId: "agent-1", runCount: 8, completedRuns: 7, failedRuns: 1, totalTokens: 18000,
    durationMs: 0, costUsd: null, costReportedRows: 0, costTotalRows: 8, costMissingRuns: 0,
  }],
};

test("usage summary maps the wire shape to camelCase, defaults optional metrics, and tolerates null lists", () => {
  expect(UsageSummarySchema.parse(summary)).toEqual(summaryView);
  expect(UsageSummarySchema.parse({ ...summary, daily: null, by_model: null, by_agent: undefined }))
    .toMatchObject({ daily: [], byModel: [], byAgent: [] });

  const enriched = UsageSummarySchema.parse({
    ...summary,
    totals: { ...totals, duration_ms: 2_694_000 },
    daily: [{
      date: "2026-11-28", run_count: 3, total_tokens: 9200,
      input_tokens: 5200, output_tokens: 1800, cache_read_tokens: 2000, cache_write_tokens: 200,
      duration_ms: 95_000, cost_usd: 0.0412,
    }],
    by_model: [{ ...summary.by_model[0], duration_ms: 1_800_000 }],
    by_agent: [{ ...summary.by_agent[0], duration_ms: 1_500_000, cost_missing_runs: 3 }],
  });
  expect(enriched.totals.durationMs).toBe(2_694_000);
  expect(enriched.daily[0]).toMatchObject({
    inputTokens: 5200, outputTokens: 1800, cacheReadTokens: 2000, cacheWriteTokens: 200, durationMs: 95_000,
  });
  expect(enriched.byModel[0]?.durationMs).toBe(1_800_000);
  expect(enriched.byAgent[0]).toMatchObject({ durationMs: 1_500_000, costMissingRuns: 3 });
});

test.each([
  { ...summary, range: "90d" },
  { ...summary, scope: "everyone" },
  { ...summary, totals: { ...totals, cost_usd: undefined } },
  { ...summary, totals: { ...totals, run_count: -1 } },
  { ...summary, totals: { ...totals, duration_ms: -5 } },
  { ...summary, by_agent: [{ ...summary.by_agent[0], cost_missing_runs: -1 }] },
  { ...summary, daily: [{ date: "yesterday", run_count: 1, total_tokens: 1, cost_usd: null }] },
])("rejects a malformed usage summary %#", async response => {
  const api = createApiClient({ baseUrl: "", fetch: vi.fn().mockResolvedValue(Response.json(response)) });
  await expect(api.getUsageSummary({ range: "30d", scope: "issue" })).rejects.toMatchObject({ code: "invalid_response" });
});

test("getUsageSummary sends range and scope as query parameters within the workspace", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({ ...summary, range: "7d", scope: "my_chats" }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "active" });
  await expect(api.getUsageSummary({ range: "7d", scope: "my_chats" }, { workspaceId: ws }))
    .resolves.toMatchObject({ range: "7d", scope: "my_chats" });
  const [url, init] = fetch.mock.calls[0] ?? [];
  expect(url).toBe("/api/usage/summary?range=7d&scope=my_chats");
  expect(init?.method).toBe("GET");
  expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe(ws);
});

test("usage summary queries are keyed by workspace, range and scope", async () => {
  const getUsageSummary = vi.fn<ApiClient["getUsageSummary"]>().mockResolvedValue(UsageSummarySchema.parse(summary));
  const api = { ...createApiClient({ baseUrl: "" }), getUsageSummary };
  await client.fetchQuery(usageSummaryQueryOptions(api, ws, { range: "30d", scope: "issue" }));
  await client.fetchQuery(usageSummaryQueryOptions(api, ws, { range: "all", scope: "my_chats" }));
  expect(getUsageSummary.mock.calls.map(([input, scope]) => [input, scope?.workspaceId])).toEqual([
    [{ range: "30d", scope: "issue" }, ws], [{ range: "all", scope: "my_chats" }, ws],
  ]);
  expect(client.getQueryCache().getAll().map(query => query.queryKey)).toEqual([
    workKeys.usageSummary(ws, "30d", "issue"), workKeys.usageSummary(ws, "all", "my_chats"),
  ]);
  expect(workKeys.usageSummary(ws, "7d", "issue")).not.toEqual(workKeys.usageSummary("other", "7d", "issue"));
});

test("deleteRuntime sends an encoded DELETE with CSRF and parses unbound agents", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(
    Response.json({ deleted_runtime_id: "r/1", unbound_agent_ids: ["a", "b"] }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "active", getCsrfToken: () => "csrf" });
  await expect(api.deleteRuntime("r/1", { workspaceId: ws }))
    .resolves.toEqual({ deletedRuntimeId: "r/1", unboundAgentIds: ["a", "b"] });
  const [url, init] = fetch.mock.calls[0] ?? [];
  expect(url).toBe("/api/runtimes/r%2F1");
  expect(init?.method).toBe("DELETE");
  const headers = new Headers(init?.headers);
  expect(headers.get("X-Workspace-ID")).toBe(ws);
  expect(headers.get("X-CSRF-Token")).toBe("csrf");
  expect(DeleteRuntimeResultSchema.parse({ deleted_runtime_id: "r", unbound_agent_ids: null }).unboundAgentIds).toEqual([]);
});

test("deleteRuntime surfaces conflict codes", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(
    Response.json({ error: { code: "runtime_online", message: "online" } }, { status: 409 }));
  const api = createApiClient({ baseUrl: "", fetch });
  await expect(api.deleteRuntime("r")).rejects.toMatchObject({ status: 409, code: "runtime_online" });
});

test("deleting a runtime refreshes runtimes and agents and drops the runtime's probes", async () => {
  const deleteRuntime = vi.fn<ApiClient["deleteRuntime"]>().mockResolvedValue({ deletedRuntimeId: "r", unboundAgentIds: ["a"] });
  const api = { ...createApiClient({ baseUrl: "" }), deleteRuntime };
  const keys = [
    workKeys.runtimes(ws), workKeys.agents(ws), workKeys.agents(ws, true), workKeys.agent(ws, "a"),
    workKeys.runtimes("other"), workKeys.agents("other"),
  ];
  for (const key of keys) client.setQueryData(key, "before");
  client.setQueryData(workKeys.runtimeModels(ws, "r"), "models");
  client.setQueryData(workKeys.runtimeModels(ws, "kept"), "models");
  await useDeleteRuntimeMutation(api, ws).mutateAsync("r");
  expect(deleteRuntime).toHaveBeenCalledWith("r", { workspaceId: ws });
  expect(keys.map(key => client.getQueryState(key)?.isInvalidated)).toEqual([true, true, true, true, false, false]);
  expect(client.getQueryData(workKeys.runtimeModels(ws, "r"))).toBeUndefined();
  expect(client.getQueryData(workKeys.runtimeModels(ws, "kept"))).toBe("models");
});

test("issue usage and workload reads scope and validate their responses", async () => {
  const issueTotals = { ...totals, retry_count: 3, cost_missing_runs: 2, cost_usd: 0 };
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ totals: issueTotals, by_agent: [{ ...issueTotals, agent_id: "agent-1" }] }))
    .mockResolvedValueOnce(Response.json({ agents: [{ agent_id: "agent-1", online: true, queued: 1, running: 2 }] }))
    .mockResolvedValueOnce(Response.json({ agents: [{ agent_id: "agent-1", online: true, queued: -1, running: 2 }] }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "active" });
  await expect(api.getIssueUsage("BAT/12", { workspaceId: ws })).resolves.toMatchObject({
    totals: { retryCount: 3, costMissingRuns: 2, costUsd: 0 },
    byAgent: [{ agentId: "agent-1", totalTokens: 27700 }],
  });
  await expect(api.getAgentWorkload({ workspaceId: ws })).resolves.toEqual({
    agents: [{ agentId: "agent-1", online: true, queued: 1, running: 2, runCount: 0, lastActiveAt: null, lastRunChatId: null }],
  });
  await expect(api.getAgentWorkload({ workspaceId: ws })).rejects.toMatchObject({ code: "invalid_response" });
  expect(fetch.mock.calls.map(([url, init]) => [url, new Headers(init?.headers).get("X-Workspace-ID")])).toEqual([
    ["/api/issues/BAT%2F12/usage", ws], ["/api/agents/workload", ws], ["/api/agents/workload", ws],
  ]);
});
