// @vitest-environment node
import { MutationObserver, QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  controlIssueEnvironmentBody,
  createApiClient,
  DeclaredEnvironmentSpecSchema,
  issueEnvironmentLogsQueryOptions,
  IssueEnvironmentListSchema,
  IssueEnvironmentLogsSchema,
  IssueEnvironmentSchema,
  issueEnvironmentsQueryOptions,
  useControlIssueEnvironment,
  useIssueEnvironmentLogs,
  useIssueEnvironments,
  workKeys,
} from "../index";

const now = "2026-12-01T12:00:00Z";
const ws = "22222222-2222-4222-8222-222222222222";
const issueId = "issue-42";

const wireEnv = {
  id: "env-1",
  workspace_id: ws,
  issue_id: issueId,
  run_id: "run-9",
  runtime_id: "runtime-1",
  local_key: "web-preview",
  name: "web",
  label: "Web Dev Server",
  kind: "http",
  url: "http://localhost:3100",
  port: 3100,
  state: "running",
  detail: "Ready in 420ms",
  log_excerpt: "Listening on :3100",
  controllable: true,
  started_at: now,
  ended_at: null,
  created_at: now,
  updated_at: now,
};

const wireSpec = {
  name: "storybook",
  label: "Storybook",
  command: "pnpm storybook -p 6006",
  port: 6006,
  runtime_id: "runtime-1",
  machine_name: "Build station",
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@tanstack/react-query")>();
  return {
    ...actual,
    useQueryClient: () => client,
    useQuery: (options: ConstructorParameters<typeof QueryObserver>[1]) => {
      const observer = new actual.QueryObserver(client, options);
      return observer.getCurrentResult();
    },
    useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
      mutateAsync: new actual.MutationObserver(client, options).mutate,
    }),
  };
});

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("issue environment schemas and body builders transform wire payloads cleanly", () => {
  expect(IssueEnvironmentSchema.parse(wireEnv)).toEqual({
    id: "env-1",
    workspaceId: ws,
    issueId,
    runId: "run-9",
    runtimeId: "runtime-1",
    localKey: "web-preview",
    name: "web",
    label: "Web Dev Server",
    kind: "http",
    url: "http://localhost:3100",
    port: 3100,
    state: "running",
    detail: "Ready in 420ms",
    logExcerpt: "Listening on :3100",
    controllable: true,
    startedAt: now,
    endedAt: null,
    createdAt: now,
    updatedAt: now,
  });

  expect(DeclaredEnvironmentSpecSchema.parse(wireSpec)).toEqual({
    name: "storybook",
    label: "Storybook",
    command: "pnpm storybook -p 6006",
    port: 6006,
    runtimeId: "runtime-1",
    machineName: "Build station",
  });

  expect(IssueEnvironmentListSchema.parse({ environments: null, specs: null })).toEqual({
    environments: [],
    specs: [],
  });

  expect(IssueEnvironmentLogsSchema.parse({
    environment_id: "env-1",
    name: "web",
    logs: "line 1\nline 2",
    truncated: true,
  })).toEqual({
    environmentId: "env-1",
    name: "web",
    logs: "line 1\nline 2",
    truncated: true,
  });

  expect(controlIssueEnvironmentBody({
    action: "start",
    name: "storybook",
    runtimeId: "runtime-1",
  })).toEqual({
    action: "start",
    name: "storybook",
    runtime_id: "runtime-1",
  });

  expect(controlIssueEnvironmentBody({
    action: "restart",
    environmentId: "env-1",
  })).toEqual({
    action: "restart",
    environment_id: "env-1",
  });
});

test("issue environment queries, control mutation, logs query, and realtime sync work end-to-end", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith(`/api/issues/${issueId}/environments`) && method === "GET") {
      return Response.json({ environments: [wireEnv], specs: [wireSpec] });
    }
    if (url.endsWith(`/api/issues/${issueId}/environments/control`) && method === "POST") {
      return Response.json({ ok: true });
    }
    if (url.endsWith(`/api/issues/${issueId}/environments/env-1/logs`) && method === "GET") {
      return Response.json({
        environment_id: "env-1",
        name: "web",
        logs: "Server listening on http://localhost:3100",
        truncated: false,
      });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(client.fetchQuery(issueEnvironmentsQueryOptions(api, ws, issueId))).resolves.toMatchObject({
    environments: [{ id: "env-1", url: "http://localhost:3100", state: "running" }],
    specs: [{ name: "storybook", port: 6006 }],
  });
  expect(useIssueEnvironments(api, ws, issueId).data?.environments).toHaveLength(1);

  await expect(client.fetchQuery(issueEnvironmentLogsQueryOptions(api, ws, issueId, "env-1"))).resolves.toEqual({
    environmentId: "env-1",
    name: "web",
    logs: "Server listening on http://localhost:3100",
    truncated: false,
  });
  expect(useIssueEnvironmentLogs(api, ws, issueId, "env-1").data?.logs).toContain("localhost:3100");

  // Control mutation invalidates both list and logs caches for the issue
  client.setQueryData(workKeys.issueEnvironments(ws, issueId), { environments: [], specs: [] });
  client.setQueryData(workKeys.issueEnvironmentLogs(ws, issueId, "env-1"), {
    environmentId: "env-1",
    name: "web",
    logs: "",
    truncated: false,
  });

  await useControlIssueEnvironment(api, ws).mutateAsync({
    issueId,
    input: { action: "stop", environmentId: "env-1", name: "web", runtimeId: "runtime-1" },
  });

  expect(calls.find(call => call.method === "POST")).toEqual({
    url: `https://baton.test/api/issues/${issueId}/environments/control`,
    method: "POST",
    body: {
      action: "stop",
      environment_id: "env-1",
      name: "web",
      runtime_id: "runtime-1",
    },
  });
  expect(client.getQueryState(workKeys.issueEnvironments(ws, issueId))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issueEnvironmentLogs(ws, issueId, "env-1"))?.isInvalidated).toBe(true);

  // Realtime issue_environment:changed invalidates both list and logs caches
  client.setQueryData(workKeys.issueEnvironments(ws, issueId), { environments: [], specs: [] });
  client.setQueryData(workKeys.issueEnvironmentLogs(ws, issueId, "env-1"), {
    environmentId: "env-1",
    name: "web",
    logs: "",
    truncated: false,
  });

  applyRealtimeEvents(client, ws, [
    {
      type: "issue_environment:changed",
      workspace_id: ws,
      actor: null,
      payload: { issue_id: issueId },
    },
  ]);

  expect(client.getQueryState(workKeys.issueEnvironments(ws, issueId))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issueEnvironmentLogs(ws, issueId, "env-1"))?.isInvalidated).toBe(true);
});
