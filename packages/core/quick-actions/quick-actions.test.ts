// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  createApiClient,
  QuickActionListSchema,
  QuickActionSchema,
  quickActionsQueryOptions,
  RunQuickActionResultSchema,
  useCreateQuickActionMutation,
  useDeleteQuickActionMutation,
  useRunQuickActionMutation,
  useUpdateQuickActionMutation,
  workKeys,
} from "../index";

const now = "2026-11-30T16:00:00Z";
const ws = "ws-1";

const wireAction = {
  id: "qa/1",
  workspace_id: ws,
  name: "Request Security Review",
  description: "Ask security squad to audit diff",
  prompt: "Please audit the latest changes for auth and injection risks.",
  target_agent_id: null,
  target_squad_id: "squad-sec",
  target_status_key: "in_review",
  use_count: 4,
  created_by: "user-1",
  created_at: now,
  updated_at: now,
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

test("quick action schemas map fields and defaults", () => {
  expect(QuickActionSchema.parse(wireAction)).toEqual({
    id: "qa/1",
    workspaceId: ws,
    name: "Request Security Review",
    description: "Ask security squad to audit diff",
    prompt: wireAction.prompt,
    targetAgentId: null,
    targetSquadId: "squad-sec",
    targetStatusKey: "in_review",
    visibility: "workspace",
    useCount: 4,
    createdBy: "user-1",
    createdAt: now,
    updatedAt: now,
  });

  expect(QuickActionSchema.parse({ ...wireAction, visibility: "private" }).visibility).toBe("private");
  expect(QuickActionSchema.parse({ ...wireAction, visibility: "future_scope" }).visibility).toBe("workspace");

  expect(QuickActionListSchema.parse({ quick_actions: null })).toEqual({ quickActions: [] });
  expect(RunQuickActionResultSchema.parse({ comment_id: "cmt-1", moved_status_key: "in_review" })).toEqual({
    commentId: "cmt-1",
    movedStatusKey: "in_review",
    runQueued: false,
    triggeredRuns: [],
    runInputs: [],
  });
  expect(RunQuickActionResultSchema.parse({
    comment_id: "cmt-2",
    moved_status_key: "",
    run_queued: true,
    triggered_runs: [{ id: "run-1", agent_id: "agent-1", status: "future_run_state" }],
    run_inputs: [{
      id: "inp-1", run_id: "run-1", kind: "future_input_kind", source_comment_id: "cmt-2", source_chat_message_id: null,
      author_type: "member", author_id: "user-1", body: "Audit", status: "future_status", failure_reason: "",
      fallback_run_id: null, delivered_at: null, created_at: now,
    }],
  })).toMatchObject({
    commentId: "cmt-2",
    movedStatusKey: "",
    runQueued: true,
    triggeredRuns: [{ id: "run-1", status: "unknown" }],
    runInputs: [{ id: "inp-1", kind: "unknown", status: "unknown" }],
  });
  expect(RunQuickActionResultSchema.parse({ triggered_runs: null, run_inputs: null, run_queued: null })).toEqual({
    commentId: "",
    movedStatusKey: "",
    runQueued: false,
    triggeredRuns: [],
    runInputs: [],
  });
});

test("quick action queries and mutations send expected payloads and invalidate caches", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/quick-actions") && method === "GET") return Response.json({ quick_actions: [wireAction] });
    if (url.endsWith("/api/quick-actions") && method === "POST") return Response.json({ quick_action: wireAction });
    if (url.endsWith("/api/quick-actions/qa%2F1") && method === "PATCH") return Response.json(wireAction);
    if (url.endsWith("/api/quick-actions/qa%2F1") && method === "DELETE") return new Response(null, { status: 204 });
    if (url.endsWith("/api/issues/issue-1/quick-actions/qa%2F1/run") && method === "POST") {
      return Response.json({ comment_id: "cmt-9", moved_status_key: "in_review" });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(client.fetchQuery(quickActionsQueryOptions(api, ws))).resolves.toMatchObject({
    quickActions: [{ id: "qa/1", targetSquadId: "squad-sec" }],
  });

  client.setQueryData(workKeys.quickActions(ws), { quickActions: [] });
  await useCreateQuickActionMutation(api, ws).mutateAsync({
    name: "Audit",
    prompt: "Audit diff",
    targetSquadId: "squad-sec",
    targetStatusKey: "in_review",
    visibility: "private",
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/quick-actions",
    method: "POST",
    body: {
      name: "Audit",
      prompt: "Audit diff",
      target_squad_id: "squad-sec",
      target_status_key: "in_review",
      visibility: "private",
    },
  });
  expect(client.getQueryState(workKeys.quickActions(ws))?.isInvalidated).toBe(true);

  await useUpdateQuickActionMutation(api, ws).mutateAsync({
    id: "qa/1",
    input: { targetAgentId: "agent-1", targetSquadId: null },
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/quick-actions/qa%2F1",
    method: "PATCH",
    body: { target_agent_id: "agent-1", target_squad_id: null },
  });

  client.setQueryData(workKeys.quickActions(ws), { quickActions: [] });
  client.setQueryData(workKeys.comments(ws, "issue-1"), { comments: [] });
  client.setQueryData(workKeys.activities(ws, "issue-1"), { activities: [] });
  client.setQueryData(workKeys.issue(ws, "issue-1"), { id: "issue-1" });
  const runResult = await useRunQuickActionMutation(api, ws).mutateAsync({ id: "qa/1", issueId: "issue-1" });
  expect(runResult).toEqual({
    commentId: "cmt-9",
    movedStatusKey: "in_review",
    runQueued: false,
    triggeredRuns: [],
    runInputs: [],
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/issues/issue-1/quick-actions/qa%2F1/run",
    method: "POST",
    body: undefined,
  });
  expect(client.getQueryState(workKeys.quickActions(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.comments(ws, "issue-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.activities(ws, "issue-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issue(ws, "issue-1"))?.isInvalidated).toBe(true);

  await useDeleteQuickActionMutation(api, ws).mutateAsync("qa/1");
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/quick-actions/qa%2F1", method: "DELETE" });
});
