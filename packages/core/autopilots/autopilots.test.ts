// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  AutopilotListSchema,
  AutopilotRunListSchema,
  AutopilotRunSchema,
  autopilotRunsQueryOptions,
  AutopilotSchema,
  autopilotsQueryOptions,
  createApiClient,
  CronPreviewSchema,
  fetchCronPreview,
  useCreateAutopilotMutation,
  useDeleteAutopilotMutation,
  useTriggerAutopilotMutation,
  useUpdateAutopilotMutation,
  workKeys,
} from "../index";

const now = "2026-11-30T16:00:00Z";
const nextRun = "2026-12-01T01:00:00Z";
const ws = "ws-1";

const wireAutopilot = {
  id: "ap/1",
  workspace_id: ws,
  name: "Nightly Dependency Audit",
  description: "Check outdated dependencies every morning",
  trigger_kind: "schedule",
  enabled: true,
  cron_expression: "0 9 * * 1-5",
  timezone: "Asia/Shanghai",
  webhook_token: "wh_tok_123",
  payload_filter_path: "action",
  payload_filter_value: "opened",
  project_id: "proj-1",
  assignee_type: "agent",
  assignee_id: "agent-1",
  issue_title_template: "Dependency audit {{date}}",
  issue_description_template: "Run audit and open PR if needed.",
  last_run_at: now,
  next_run_at: nextRun,
  run_count: 12,
  created_by: "user-1",
  created_at: now,
  updated_at: now,
};

const wireRun = {
  id: "apr-1",
  workspace_id: ws,
  autopilot_id: "ap/1",
  source: "manual",
  status: "succeeded",
  issue_id: "issue-99",
  issue_identifier: "BAT-99",
  error_message: "",
  created_at: now,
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

test("autopilot, run, and cron preview schemas map fields and defaults", () => {
  expect(AutopilotSchema.parse(wireAutopilot)).toEqual({
    id: "ap/1",
    workspaceId: ws,
    name: "Nightly Dependency Audit",
    description: "Check outdated dependencies every morning",
    executionMode: "create_issue",
    runChatId: null,
    triggerKind: "schedule",
    enabled: true,
    cronExpression: "0 9 * * 1-5",
    timezone: "Asia/Shanghai",
    webhookToken: "wh_tok_123",
    payloadFilterPath: "action",
    payloadFilterValue: "opened",
    conditions: null,
    projectId: "proj-1",
    assigneeType: "agent",
    assigneeId: "agent-1",
    issueTitleTemplate: "Dependency audit {{date}}",
    issueDescriptionTemplate: "Run audit and open PR if needed.",
    lastRunAt: now,
    nextRunAt: nextRun,
    runCount: 12,
    createdBy: "user-1",
    createdAt: now,
    updatedAt: now,
  });

  expect(AutopilotRunSchema.parse(wireRun)).toEqual({
    id: "apr-1",
    workspaceId: ws,
    autopilotId: "ap/1",
    source: "manual",
    triggerSource: "manual",
    sourceIssueId: null,
    sourceCommentId: null,
    status: "succeeded",
    issueId: "issue-99",
    issueIdentifier: "BAT-99",
    chatId: null,
    runId: null,
    errorMessage: "",
    createdAt: now,
  });

  // Run-only autopilot & chat run fields + fallback for unknown execution_mode from newer/older servers.
  expect(AutopilotSchema.parse({ ...wireAutopilot, execution_mode: "run_only", run_chat_id: "chat-7" })).toMatchObject({
    executionMode: "run_only",
    runChatId: "chat-7",
  });
  expect(AutopilotSchema.parse({ ...wireAutopilot, execution_mode: "future_mode" })).toMatchObject({
    executionMode: "create_issue",
    runChatId: null,
  });
  expect(AutopilotRunSchema.parse({
    ...wireRun,
    issue_id: null,
    issue_identifier: "",
    chat_id: "chat-7",
    run_id: "run-42",
  })).toMatchObject({
    issueId: null,
    issueIdentifier: "",
    chatId: "chat-7",
    runId: "run-42",
  });

  expect(AutopilotListSchema.parse({ autopilots: null })).toEqual({ autopilots: [] });
  expect(AutopilotRunListSchema.parse({ runs: null })).toEqual({ runs: [] });
  expect(CronPreviewSchema.parse({ valid: true, next_runs: [nextRun], error: null })).toEqual({
    valid: true,
    nextRuns: [nextRun],
    error: "",
  });
  expect(CronPreviewSchema.parse({ valid: false, error: "invalid cron" })).toEqual({
    valid: false,
    nextRuns: [],
    error: "invalid cron",
  });
});

test("autopilot queries, cron preview, and mutations hit expected routes and invalidate caches", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/autopilots") && method === "GET") return Response.json({ autopilots: [wireAutopilot] });
    if (url.endsWith("/api/autopilots/ap%2F1/runs") && method === "GET") return Response.json({ runs: [wireRun] });
    if (url.includes("/api/autopilots/cron-preview") && method === "GET") {
      return Response.json({ valid: true, next_runs: [nextRun], error: "" });
    }
    if (url.endsWith("/api/autopilots") && method === "POST") return Response.json({ autopilot: wireAutopilot });
    if (url.endsWith("/api/autopilots/ap%2F1") && method === "PATCH") return Response.json(wireAutopilot);
    if (url.endsWith("/api/autopilots/ap%2F1") && method === "DELETE") return new Response(null, { status: 204 });
    if (url.endsWith("/api/autopilots/ap%2F1/trigger") && method === "POST") return Response.json({ run: wireRun });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(client.fetchQuery(autopilotsQueryOptions(api, ws))).resolves.toMatchObject({
    autopilots: [{ id: "ap/1", cronExpression: "0 9 * * 1-5" }],
  });
  await expect(client.fetchQuery(autopilotRunsQueryOptions(api, ws, "ap/1"))).resolves.toMatchObject({
    runs: [{ id: "apr-1", issueIdentifier: "BAT-99" }],
  });

  const preview = await fetchCronPreview(api, "0 9 * * 1-5", "Asia/Shanghai", { workspaceId: ws });
  expect(preview).toEqual({ valid: true, nextRuns: [nextRun], error: "" });
  expect(calls.at(-1)?.url).toBe("https://baton.test/api/autopilots/cron-preview?expr=0+9+*+*+1-5&tz=Asia%2FShanghai");

  client.setQueryData(workKeys.autopilots(ws), { autopilots: [] });
  await useCreateAutopilotMutation(api, ws).mutateAsync({
    name: "Audit",
    triggerKind: "schedule",
    cronExpression: "0 9 * * 1-5",
    timezone: "UTC",
    issueTitleTemplate: "Audit",
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/autopilots",
    method: "POST",
    body: {
      name: "Audit",
      trigger_kind: "schedule",
      cron_expression: "0 9 * * 1-5",
      timezone: "UTC",
      issue_title_template: "Audit",
    },
  });
  expect(client.getQueryState(workKeys.autopilots(ws))?.isInvalidated).toBe(true);

  await useCreateAutopilotMutation(api, ws).mutateAsync({
    name: "Digest",
    executionMode: "run_only",
    triggerKind: "schedule",
    cronExpression: "0 9 * * 1-5",
    timezone: "UTC",
    assigneeType: "agent",
    assigneeId: "agent-1",
    issueDescriptionTemplate: "Daily summary",
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/autopilots",
    method: "POST",
    body: {
      name: "Digest",
      execution_mode: "run_only",
      trigger_kind: "schedule",
      cron_expression: "0 9 * * 1-5",
      timezone: "UTC",
      assignee_type: "agent",
      assignee_id: "agent-1",
      issue_description_template: "Daily summary",
    },
  });

  await useUpdateAutopilotMutation(api, ws).mutateAsync({ id: "ap/1", input: { enabled: false, executionMode: "run_only" } });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/autopilots/ap%2F1",
    method: "PATCH",
    body: { enabled: false, execution_mode: "run_only" },
  });

  client.setQueryData(workKeys.autopilots(ws), { autopilots: [] });
  client.setQueryData(workKeys.autopilotRuns(ws, "ap/1"), { runs: [] });
  client.setQueryData(workKeys.issues(ws, {}), { issues: [] });
  client.setQueryData(workKeys.chatSummary(ws), { unreadCount: 0, runningCount: 0 });
  await expect(useTriggerAutopilotMutation(api, ws).mutateAsync("ap/1")).resolves.toMatchObject({ id: "apr-1" });
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/autopilots/ap%2F1/trigger", method: "POST" });
  expect(client.getQueryState(workKeys.autopilots(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.autopilotRuns(ws, "ap/1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issues(ws, {}))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.chatSummary(ws))?.isInvalidated).toBe(true);

  client.setQueryData(workKeys.autopilots(ws), { autopilots: [] });
  client.setQueryData(workKeys.autopilotRuns(ws, "ap/1"), { runs: [] });
  await useDeleteAutopilotMutation(api, ws).mutateAsync("ap/1");
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/autopilots/ap%2F1", method: "DELETE" });
  expect(client.getQueryState(workKeys.autopilotRuns(ws, "ap/1"))).toBeUndefined();
  expect(client.getQueryState(workKeys.autopilots(ws))?.isInvalidated).toBe(true);
});
