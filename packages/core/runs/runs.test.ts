import { MutationObserver, QueryClient, QueryObserver, onlineManager } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  activeIssueRunsQueryOptions, fallbackRunInput, knownRunTriggerKinds, listRunInputs, RunCompareSchema,
  RunContextReceiptSchema, RunInputSchema, RunSchema, RunStatusSchema, VerificationCheckResultSchema,
  createApiClient, drainRunEvents, issueRunsQueryOptions, runCompareQueryOptions, runEventsQueryOptions,
  runInputsQueryOptions, runQueryOptions, runUsageQueryOptions, runsQueryOptions, useCancelRunMutation,
  useFallbackRunInput, usePurgeRunTranscriptMutation, useRetryRunMutation,
  workKeys, type ApiClient, type RunEventPage,
} from "../index";

const now = "2026-11-27T01:00:00.123456Z";
const ws = "ws";
const id = "run/#";
const run = {
  id, workspace_id: ws, issue_id: "issue", agent_id: "agent", runtime_id: null,
  trigger_kind: "assignment", triggered_by_type: "member", triggered_by_id: "owner",
  status: "queued", attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "",
  claimed_at: null, started_at: null, finished_at: null, last_heartbeat_at: null,
  created_at: now, updated_at: now,
};
const runView = {
  id, workspaceId: ws, scope: "issue", issueId: "issue", chatId: null, squadId: null,
  agentId: "agent", runtimeId: null,
  triggerKind: "assignment", triggeredBy: { type: "member", id: "owner" },
  status: "queued", attempt: 1, retryOfRunId: null,
  routeIndex: 0, routedFromRunId: null, routeReason: "", effectiveModel: "",
  failureKind: "", failureMessage: "",
  branchName: "", leftoverRef: "", prUrl: "",
  steerable: false, runMode: "json", contextReceipt: null, verificationResults: [],
  transcriptPurgedAt: null, transcriptPurgedBy: null, evidence: null,
  claimedAt: null, startedAt: null, finishedAt: null, lastHeartbeatAt: null, createdAt: now, updatedAt: now,
};
const event = (seq: number) => ({ seq, kind: "message", payload: { type: "block", text: "hello" }, created_at: now });
const eventView = (seq: number) => ({ seq, kind: "message", payload: { type: "block", text: "hello" }, createdAt: now });
const usage = {
  provider: "provider", model: "model", input_tokens: 1, output_tokens: 2, cache_read_tokens: 3,
  cache_write_tokens: 4, total_tokens: 10, cost_usd: null, observation_seq: 7,
};
const usageView = {
  provider: "provider", model: "model", inputTokens: 1, outputTokens: 2, cacheReadTokens: 3,
  cacheWriteTokens: 4, totalTokens: 10, costUsd: null, observationSeq: 7,
};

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
afterEach(() => {
  client.clear();
  onlineManager.setOnline(true);
});

test.each(["queued", "claimed", "running", "completed", "failed", "cancelled"])("parses status %s", status => {
  expect(RunStatusSchema.parse(status)).toBe(status);
});

test("parses the evidence level and falls back for unknown levels", () => {
  expect(RunSchema.parse({ ...run, status: "completed", evidence: "checked", evidence_checks: 2 }).evidence)
    .toEqual({ level: "checked", checks: 2 });
  expect(RunSchema.parse({ ...run, status: "completed", evidence: "no_change" }).evidence)
    .toEqual({ level: "no_change", checks: 0 });
  expect(RunSchema.parse({ ...run, status: "completed", evidence: "peer_reviewed", evidence_checks: 1 }).evidence)
    .toEqual({ level: "self_reported", checks: 0 });
  expect(RunSchema.parse({ ...run, evidence: null }).evidence).toBeNull();
  expect(RunSchema.parse(run).evidence).toBeNull();
});

test("maps future statuses and the optional session field and strips private data", () => {
  expect(RunSchema.parse({ ...run, status: "future", session_id: "session", token_hash: "secret" }))
    .toEqual({ ...runView, status: "unknown", sessionId: "session" });
  expect(RunStatusSchema.safeParse(null).success).toBe(false);
});

type Endpoint = [(api: ApiClient) => Promise<unknown>, string, string, unknown, unknown];
test.each<Endpoint>([
  [api => api.listRuns(), "GET", "/runs", { runs: [run], next_cursor: null }, { runs: [runView] }],
  [api => api.listRuns({ issueId: "issue", agentId: "agent", status: "running", cursor: "a +/=", limit: 20 }),
    "GET", "/runs?issue_id=issue&agent_id=agent&status=running&cursor=a+%2B%2F%3D&limit=20",
    { runs: [], next_cursor: "next" }, { runs: [], nextCursor: "next" }],
  [api => api.listIssueRuns("APP/1"), "GET", "/issues/APP%2F1/runs", { runs: [run], next_cursor: null }, { runs: [runView] }],
  [api => api.getRun(id), "GET", "/runs/run%2F%23", run, runView],
  [api => api.cancelRun(id), "POST", "/runs/run%2F%23/cancel",
    { ...run, status: "cancelled", finished_at: now }, { ...runView, status: "cancelled", finishedAt: now }],
  [api => api.retryRun(id), "POST", "/runs/run%2F%23/retry",
    { ...run, id: "retry-1", status: "queued", trigger_kind: "retry", attempt: 2, retry_of_run_id: id },
    { ...runView, id: "retry-1", status: "queued", triggerKind: "retry", attempt: 2, retryOfRunId: id }],
  [api => api.listRunEvents(id), "GET", "/runs/run%2F%23/events",
    { events: [], has_more: false, next_after_seq: 0 }, { events: [], hasMore: false, nextAfterSeq: 0 }],
  [api => api.listRunEvents(id, { afterSeq: 0, limit: 1 }), "GET", "/runs/run%2F%23/events?after_seq=0&limit=1",
    { events: [event(1)], has_more: true, next_after_seq: 1 },
    { events: [eventView(1)], hasMore: true, nextAfterSeq: 1 }],
  [api => api.listRunEvents(id), "GET", "/runs/run%2F%23/events",
    { events: [{ ...event(1), id: "event", run_id: id }], has_more: false, next_after_seq: 1 },
    { events: [{ ...eventView(1), id: "event", runId: id }], hasMore: false, nextAfterSeq: 1 }],
  [api => api.purgeRunTranscript(id), "POST", "/runs/run%2F%23/purge-transcript",
    { transcript_purged_at: now, transcript_purged_by: "admin", events_deleted: 12 },
    { transcriptPurgedAt: now, transcriptPurgedBy: "admin", eventsDeleted: 12 }],
  [api => api.getRun(id), "GET", "/runs/run%2F%23",
    { ...run, status: "completed", transcript_purged_at: now, transcript_purged_by: "admin" },
    { ...runView, status: "completed", transcriptPurgedAt: now, transcriptPurgedBy: "admin" }],
  [api => api.getRunUsage(id), "GET", "/runs/run%2F%23/usage",
    { usage: [usage, { ...usage, cost_usd: 0, updated_at: now }] },
    { usage: [usageView, { ...usageView, costUsd: 0, updatedAt: now }] }],
])("parses and scopes run endpoint %#", async (call, method, path, response, result) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json(response));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });
  await expect(call(api)).resolves.toEqual(result);
  expect(fetch).toHaveBeenCalledOnce();
  const [url, init] = fetch.mock.calls[0] ?? [];
  expect(url).toBe(`/api${path}`);
  expect(init).toMatchObject({ method, credentials: "include" });
  expect(init?.body).toBeUndefined();
  const headers = new Headers(init?.headers);
  expect(headers.get("X-Workspace-ID")).toBe(ws);
  expect(headers.get("X-CSRF-Token")).toBe(method === "POST" ? "csrf" : null);
});

test.each([
  [api => api.listRuns(), { runs: [], next_cursor: 2 }],
  [api => api.getRun(id), { ...run, started_at: "last night" }],
  [api => api.listRunEvents(id), { events: [{ ...event(1), payload: undefined }], has_more: false, next_after_seq: 1 }],
  [api => api.getRunUsage(id), { usage: [{ ...usage, cost_usd: undefined }] }],
] satisfies Array<[(api: ApiClient) => Promise<unknown>, unknown]>)("rejects malformed run response %#", async (call, response) => {
  const api = createApiClient({ baseUrl: "", fetch: vi.fn().mockResolvedValue(Response.json(response)) });
  await expect(call(api)).rejects.toMatchObject({ status: 200, code: "invalid_response" });
});

test("keys reads by workspace, filters and run or issue reference", async () => {
  const api = {
    ...createApiClient({ baseUrl: "" }),
    listRuns: vi.fn<ApiClient["listRuns"]>().mockResolvedValue({ runs: [] }),
    listIssueRuns: vi.fn<ApiClient["listIssueRuns"]>().mockResolvedValue({ runs: [] }),
    getRun: vi.fn<ApiClient["getRun"]>().mockResolvedValue(RunSchema.parse(run)),
    getRunUsage: vi.fn<ApiClient["getRunUsage"]>().mockResolvedValue({ usage: [] }),
  };
  const filters = { status: "queued" } as const;
  await client.fetchQuery(runsQueryOptions(api, ws, filters));
  await client.fetchQuery(runsQueryOptions(api, ws));
  await client.fetchQuery(issueRunsQueryOptions(api, ws, "APP-1"));
  await client.fetchQuery(runQueryOptions(api, ws, id));
  await client.fetchQuery(runUsageQueryOptions(api, ws, id));
  const scope = { workspaceId: ws, signal: expect.any(AbortSignal) };
  expect(api.listRuns.mock.calls).toEqual([[filters, scope], [undefined, scope]]);
  expect(api.listIssueRuns).toHaveBeenCalledWith("APP-1", undefined, scope);
  expect(api.getRun).toHaveBeenCalledWith(id, scope);
  expect(api.getRunUsage).toHaveBeenCalledWith(id, scope);
  expect(client.getQueryCache().getAll().map(query => query.queryKey)).toEqual([
    workKeys.runs(ws, filters), workKeys.runs(ws), workKeys.issueRuns(ws, "APP-1"), workKeys.run(ws, id), workKeys.runUsage(ws, id),
  ]);
});

test("keeps a retried run list bound to its cache workspace", async () => {
  let active = "A";
  const headers: (string | null)[] = [];
  const api = createApiClient({
    baseUrl: "", getWorkspaceId: () => active,
    fetch: async (_, init) => {
      const workspace = new Headers(init?.headers).get("X-Workspace-ID");
      headers.push(workspace);
      if (headers.length === 1) {
        active = "B";
        throw new TypeError("offline");
      }
      return Response.json({ runs: [{ ...run, workspace_id: workspace }], next_cursor: null });
    },
  });
  const optionsA = runsQueryOptions(api, "A");
  const optionsB = runsQueryOptions(api, "B");
  const retry = client.fetchQuery({ ...optionsA, retry: 1, retryDelay: 0 });
  await client.fetchQuery(optionsB);
  await retry;
  expect(headers).toEqual(["A", "B", "A"]);
  expect(client.getQueryData(optionsA.queryKey)?.runs[0]?.workspaceId).toBe("A");
  expect(client.getQueryData(optionsB.queryKey)?.runs[0]?.workspaceId).toBe("B");
});

test("uses the issue history cursor on the encoded identifier route", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ runs: [run], next_cursor: "page +/=" }))
    .mockResolvedValueOnce(Response.json({ runs: [{ ...run, id: "older" }], next_cursor: null }));
  const api = createApiClient({ baseUrl: "", fetch });
  const filters = { agentId: "agent", status: "queued", limit: 1 } as const;
  const first = await client.fetchQuery(issueRunsQueryOptions(api, ws, "APP/1", filters));
  const second = await client.fetchQuery(issueRunsQueryOptions(api, ws, "APP/1", { ...filters, cursor: first.nextCursor }));
  expect(second.runs[0]?.id).toBe("older");
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    "/api/issues/APP%2F1/runs?agent_id=agent&status=queued&limit=1",
    "/api/issues/APP%2F1/runs?agent_id=agent&status=queued&cursor=page+%2B%2F%3D&limit=1",
  ]);
});

test("active-run queries follow every status cursor within the originating workspace", async () => {
  let workspace = "A";
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockImplementationOnce(async () => {
      workspace = "B";
      return Response.json({ runs: [run], next_cursor: "second" });
    })
    .mockResolvedValueOnce(Response.json({ runs: [{ ...run, id: "second" }], next_cursor: null }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => workspace });
  const results = await client.fetchQuery(activeIssueRunsQueryOptions(api, "A", "issue", "queued"));
  expect(results.map(item => item.id)).toEqual([id, "second"]);
  expect(fetch.mock.calls.map(([url, init]) => [url, new Headers(init?.headers).get("X-Workspace-ID")])).toEqual([
    ["/api/issues/issue/runs?status=queued", "A"],
    ["/api/issues/issue/runs?status=queued&cursor=second", "A"],
  ]);
});

test("aborts a drain during a final fetch even if fetch ignores its signal", async () => {
  const controller = new AbortController();
  let finish!: (value: Response) => void;
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ events: [event(1)], has_more: true, next_after_seq: 1 }))
    .mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  const api = createApiClient({ baseUrl: "", fetch });
  const pending = drainRunEvents(api, id, 0, controller.signal, ws);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(fetch.mock.calls.map(([, init]) => init?.signal)).toEqual([controller.signal, controller.signal]);
  controller.abort();
  finish(Response.json({ events: [event(2)], has_more: false, next_after_seq: 2 }));
  await expect(pending).rejects.toMatchObject({ name: "AbortError" });
  expect(fetch).toHaveBeenCalledTimes(2);
});

test.each(["full client", "method-only reader"])("a direct drain through a %s keeps its workspace header", async reader => {
  let active = "A";
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockImplementationOnce(async () => {
      active = "B";
      return Response.json({ events: [event(1)], has_more: true, next_after_seq: 1 });
    })
    .mockResolvedValueOnce(Response.json({ events: [event(2)], has_more: false, next_after_seq: 2 }));
  const getWorkspaceId = vi.fn(() => active);
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId });
  if (reader === "full client") {
    await drainRunEvents(api, id);
  } else {
    await drainRunEvents({ listRunEvents: api.listRunEvents }, id, undefined, undefined, "explicit");
  }
  const expected = reader === "full client" ? "A" : "explicit";
  expect(getWorkspaceId).toHaveBeenCalledTimes(reader === "full client" ? 1 : 0);
  expect(fetch.mock.calls.map(([, init]) => new Headers(init?.headers).get("X-Workspace-ID"))).toEqual([expected, expected]);
});

test("rejects a method-only drain without a workspace before issuing a request", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>();
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "configured" });
  // @ts-expect-error Method-only readers require a workspace ID.
  await expect(drainRunEvents({ listRunEvents: api.listRunEvents }, id)).rejects.toThrow("workspaceId");
  expect(fetch).not.toHaveBeenCalled();
});

test.each([200, 500])("preserves aborts while reading an HTTP %s response body", async status => {
  const controller = new AbortController();
  let read!: () => void;
  const reading = new Promise<void>(resolve => { read = resolve; });
  const response = new Response(new ReadableStream({
    pull(stream) {
      controller.signal.addEventListener("abort", () => stream.error(controller.signal.reason), { once: true });
      read();
    },
  }, { highWaterMark: 0 }), { status });
  const api = createApiClient({ baseUrl: "", fetch: vi.fn().mockResolvedValue(response) });
  const pending = drainRunEvents(api, id, 0, controller.signal, ws);
  await reading;
  controller.abort();
  await expect(pending).rejects.toBe(controller.signal.reason);
});

test("observers get a contiguous first page while the next event page is pending", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ events: [event(1)], has_more: true, next_after_seq: 1 }))
    .mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  const api = createApiClient({ baseUrl: "", fetch });
  const observer = new QueryObserver(client, runEventsQueryOptions(api, ws, id));
  const update = vi.fn();
  const unsubscribe = observer.subscribe(update);
  try {
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    expect(update).toHaveBeenCalledWith(expect.objectContaining({
      data: { events: [eventView(1)], hasMore: true, nextAfterSeq: 1 },
    }));
    finish(Response.json({ events: [event(2)], has_more: false, next_after_seq: 2 }));
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.events).toEqual([eventView(1), eventView(2)]));
  } finally {
    unsubscribe();
  }
});

test("an offline cancellation resumes in its originating workspace", async () => {
  let active = "A";
  onlineManager.setOnline(false);
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValue(Response.json({ ...run, workspace_id: "A", status: "cancelled" }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => active });
  client.setQueryData(workKeys.runs("A"), "before");
  client.setQueryData(workKeys.runs("B"), "before");
  const stopping = useCancelRunMutation(api, active).mutateAsync(id);
  await vi.waitFor(() => expect(client.getMutationCache().getAll()[0]?.state.isPaused).toBe(true));
  expect(fetch).not.toHaveBeenCalled();
  active = "B";
  onlineManager.setOnline(true);
  await client.resumePausedMutations();
  await stopping;
  expect(fetch).toHaveBeenCalledTimes(1);
  const [, init] = fetch.mock.calls[0] ?? [];
  expect(init?.method).toBe("POST");
  expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe("A");
  expect(client.getQueryState(workKeys.runs("A"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.runs("B"))?.isInvalidated).toBe(false);
});

test("drains multiple pages from the supplied cursor and keeps sequence order", async () => {
  const listRunEvents = vi.fn<ApiClient["listRunEvents"]>()
    .mockResolvedValueOnce({ events: [eventView(5), eventView(6)], hasMore: true, nextAfterSeq: 6 })
    .mockResolvedValueOnce({ events: [eventView(7)], hasMore: true, nextAfterSeq: 7 })
    .mockResolvedValueOnce({ events: [eventView(8)], hasMore: false, nextAfterSeq: 8 });
  await expect(drainRunEvents({ listRunEvents }, id, 4, undefined, ws)).resolves.toEqual({
    events: [eventView(5), eventView(6), eventView(7), eventView(8)], hasMore: false, nextAfterSeq: 8,
  });
  expect(listRunEvents.mock.calls.map(([, input]) => input?.afterSeq)).toEqual([4, 6, 7]);
});

test.each([
  { events: [eventView(2)], hasMore: false, nextAfterSeq: 2 },
  { events: [eventView(1), eventView(1)], hasMore: true, nextAfterSeq: 1 },
  { events: [eventView(1)], hasMore: true, nextAfterSeq: 2 },
  { events: [], hasMore: true, nextAfterSeq: 0 },
])("rejects a page that skips, duplicates or stalls the cursor %#", async page => {
  const listRunEvents = vi.fn<ApiClient["listRunEvents"]>().mockResolvedValue(page);
  await expect(drainRunEvents({ listRunEvents }, id, undefined, undefined, ws)).rejects.toMatchObject({ code: "invalid_response" });
  expect(listRunEvents).toHaveBeenCalledOnce();
});

test("incrementally appends fetched events to the run cache across refetches", async () => {
  const api = {
    ...createApiClient({ baseUrl: "" }),
    listRunEvents: vi.fn<ApiClient["listRunEvents"]>()
      .mockResolvedValueOnce({ events: [eventView(1)], hasMore: false, nextAfterSeq: 1 })
      .mockResolvedValueOnce({ events: [eventView(2)], hasMore: true, nextAfterSeq: 2 })
      .mockResolvedValueOnce({ events: [eventView(3)], hasMore: false, nextAfterSeq: 3 })
      .mockResolvedValueOnce({ events: [], hasMore: false, nextAfterSeq: 3 }),
  };
  const options = runEventsQueryOptions(api, ws, id);
  expect(options.queryKey).toEqual(workKeys.runEvents(ws, id));
  await client.fetchQuery(options);
  for (let i = 0; i < 2; i++) {
    await client.invalidateQueries({ queryKey: options.queryKey });
    const page = await client.fetchQuery(options);
    expect(page.events.map(({ seq }) => seq)).toEqual([1, 2, 3]);
    expect(page.nextAfterSeq).toBe(3);
  }
  expect(api.listRunEvents.mock.calls.map(([, input]) => input?.afterSeq)).toEqual([0, 1, 2, 3]);
});

test("cancellation replaces a pending run read and invalidates workspace run lists", async () => {
  const cancelled = RunSchema.parse({ ...run, status: "cancelled" });
  let finishInitial!: (value: typeof cancelled) => void;
  const api = {
    ...createApiClient({ baseUrl: "" }),
    cancelRun: vi.fn<ApiClient["cancelRun"]>().mockResolvedValue(cancelled),
    getRun: vi.fn<ApiClient["getRun"]>()
      .mockReturnValueOnce(new Promise(resolve => { finishInitial = resolve; })).mockResolvedValue(cancelled),
  };
  const lists = [workKeys.runs(ws), workKeys.runs(ws, { agentId: "agent" }),
    workKeys.issueRuns(ws, "issue"), workKeys.issueRuns(ws, "APP-1")];
  const untouched = [workKeys.runs("other"), workKeys.run(ws, "other"), workKeys.runEvents(ws, id)];
  for (const key of [...lists, ...untouched]) client.setQueryData(key, "before");
  const pending = client.fetchQuery(runQueryOptions(api, ws, id));
  await expect(useCancelRunMutation(api, ws).mutateAsync(id)).resolves.toBe(cancelled);
  finishInitial(RunSchema.parse(run));
  await expect(pending).resolves.toBe(cancelled);
  expect(api.cancelRun).toHaveBeenCalledWith(id, { workspaceId: ws });
  expect(api.getRun).toHaveBeenCalledTimes(2);
  for (const key of lists) expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  for (const key of untouched) expect(client.getQueryState(key)?.isInvalidated).toBe(false);
});

test("failed cancellation leaves the cached run untouched", async () => {
  const runKey = workKeys.run(ws, id);
  client.setQueryData(runKey, runView);
  const api = createApiClient({ baseUrl: "", fetch: vi.fn().mockResolvedValue(Response.json({
    error: { code: "run_already_finished", message: "Already finished" },
  }, { status: 409 })) });
  await expect(useCancelRunMutation(api, ws).mutateAsync(id)).rejects.toMatchObject({ code: "run_already_finished" });
  expect(client.getQueryState(runKey)).toMatchObject({ data: runView, isInvalidated: false });
});

test("retrying a failed run calls retryRun and invalidates run lists and original run", async () => {
  const retried = RunSchema.parse({
    ...run, id: "retry-2", status: "queued", trigger_kind: "retry", attempt: 2, retry_of_run_id: id,
  });
  const api = {
    ...createApiClient({ baseUrl: "" }),
    retryRun: vi.fn<ApiClient["retryRun"]>().mockResolvedValue(retried),
  };
  const lists = [workKeys.runs(ws), workKeys.issueRuns(ws, "issue"), workKeys.run(ws, id), workKeys.run(ws, retried.id)];
  const untouched = [workKeys.runs("other"), workKeys.run(ws, "other")];
  for (const key of [...lists, ...untouched]) client.setQueryData(key, "before");
  await expect(useRetryRunMutation(api, ws).mutateAsync(id)).resolves.toBe(retried);
  expect(api.retryRun).toHaveBeenCalledWith(id, { workspaceId: ws });
  for (const key of lists) expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  for (const key of untouched) expect(client.getQueryState(key)?.isInvalidated).toBe(false);
});

test("purging a transcript drops the run's cached events and refreshes the run and its lists", async () => {
  const purge = { transcriptPurgedAt: now, transcriptPurgedBy: "admin", eventsDeleted: 2 };
  const fresh = { events: [], hasMore: false, nextAfterSeq: 0 };
  const api = {
    ...createApiClient({ baseUrl: "" }),
    purgeRunTranscript: vi.fn<ApiClient["purgeRunTranscript"]>().mockResolvedValue(purge),
    listRunEvents: vi.fn<ApiClient["listRunEvents"]>().mockResolvedValue(fresh),
  };
  const cached: RunEventPage = { events: [eventView(1), eventView(2)], hasMore: false, nextAfterSeq: 2 };
  const logs = [workKeys.runEvents(ws, id), workKeys.chatRunEvents(ws, "chat", id)];
  const keptLogs = [workKeys.runEvents(ws, "other"), workKeys.chatRunEvents(ws, "chat", "other"), workKeys.runEvents("other", id)];
  for (const key of [...logs, ...keptLogs]) client.setQueryData(key, cached);
  const refreshed = [workKeys.run(ws, id), workKeys.runs(ws), workKeys.issueRuns(ws, "issue"), workKeys.chat(ws, "chat")];
  for (const key of refreshed) client.setQueryData(key, "before");
  const observer = new QueryObserver(client, runEventsQueryOptions(api, ws, id));
  const unsubscribe = observer.subscribe(() => {});

  await expect(usePurgeRunTranscriptMutation(api, ws).mutateAsync({ runId: id, chatId: "chat" })).resolves.toBe(purge);
  expect(api.purgeRunTranscript).toHaveBeenCalledWith(id, { workspaceId: ws });
  await vi.waitFor(() => expect(client.getQueryData(workKeys.runEvents(ws, id))).toEqual(fresh));
  // The refetch starts from the first event rather than after the deleted ones.
  expect(api.listRunEvents).toHaveBeenCalledWith(id, { afterSeq: 0 }, expect.anything());
  expect(client.getQueryData(workKeys.chatRunEvents(ws, "chat", id))).toBeUndefined();
  for (const key of keptLogs) expect(client.getQueryData(key)).toEqual(cached);
  for (const key of refreshed) expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  unsubscribe();
});

test("RunSchema supports chat/squad fields, rpc mode, steerable flag, and unknown enum fallbacks", () => {
  const chatRun = RunSchema.parse({
    ...run,
    scope: "chat",
    issue_id: null,
    chat_id: "chat-1",
    squad_id: null,
    steerable: true,
    run_mode: "rpc",
  });
  expect(chatRun).toMatchObject({
    scope: "chat",
    issueId: null,
    chatId: "chat-1",
    squadId: null,
    steerable: true,
    runMode: "rpc",
  });

  const inferredChat = RunSchema.parse({ ...run, issue_id: null, chat_id: "chat-2" });
  expect(inferredChat.scope).toBe("chat");
  expect(inferredChat.runMode).toBe("json");
  expect(inferredChat.steerable).toBe(false);

  const squadRun = RunSchema.parse({ ...run, squad_id: "squad-1", scope: "future", run_mode: "future" });
  expect(squadRun).toMatchObject({ squadId: "squad-1", scope: "unknown", runMode: "unknown" });
});

test("RunInputSchema parses all statuses, optional defaults, and unknown enum fallbacks", () => {
  const statuses = ["pending", "delivered", "failed", "uncertain", "fallback_queued", "superseded"] as const;
  for (const status of statuses) {
    const parsed = RunInputSchema.parse({
      id: `inp-${status}`,
      run_id: id,
      kind: "steer_comment",
      source_comment_id: "comment-1",
      author_type: "member",
      author_id: "user-1",
      body: "Please check tests",
      status,
      created_at: now,
    });
    expect(parsed).toEqual({
      id: `inp-${status}`,
      runId: id,
      kind: "steer_comment",
      sourceCommentId: "comment-1",
      sourceChatMessageId: null,
      authorType: "member",
      authorId: "user-1",
      body: "Please check tests",
      status,
      failureReason: "",
      fallbackRunId: null,
      deliveredAt: null,
      createdAt: now,
    });
  }

  const fallback = RunInputSchema.parse({
    id: "inp-future",
    run_id: id,
    kind: "future_kind",
    source_chat_message_id: "msg-1",
    author_type: "future_actor",
    author_id: "user-1",
    body: "Hello",
    status: "future_status",
    failure_reason: "timeout",
    fallback_run_id: "run-2",
    delivered_at: now,
    created_at: now,
    updated_at: now,
  });
  expect(fallback).toMatchObject({
    kind: "unknown",
    authorType: "unknown",
    status: "unknown",
    sourceCommentId: null,
    sourceChatMessageId: "msg-1",
    failureReason: "timeout",
    fallbackRunId: "run-2",
    deliveredAt: now,
    updatedAt: now,
  });
});

test("listRunInputs, runInputsQueryOptions, fallbackRunInput, and useFallbackRunInput work end-to-end", async () => {
  const wireInput = {
    id: "inp/1",
    run_id: id,
    kind: "steer_comment",
    source_comment_id: "c-1",
    source_chat_message_id: null,
    author_type: "member",
    author_id: "u-1",
    body: "Retry this",
    status: "uncertain",
    failure_reason: "disconnected",
    fallback_run_id: null,
    delivered_at: null,
    created_at: now,
  };
  const wireFallbackResult = {
    input: { ...wireInput, status: "fallback_queued", fallback_run_id: "run-fallback" },
    run: { ...run, id: "run-fallback", trigger_kind: "followup", run_mode: "rpc" },
  };
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ inputs: [wireInput] }))
    .mockResolvedValueOnce(Response.json(wireFallbackResult))
    .mockResolvedValueOnce(Response.json(wireFallbackResult));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  const inputs = await client.fetchQuery(runInputsQueryOptions(api, ws, id));
  expect(inputs.inputs).toHaveLength(1);
  expect(inputs.inputs[0]?.status).toBe("uncertain");
  expect(fetch.mock.calls[0]?.[0]).toBe("/api/runs/run%2F%23/inputs");

  const direct = await fallbackRunInput(api, id, "inp/1", { workspaceId: ws });
  expect(direct.input.status).toBe("fallback_queued");
  expect(direct.input.fallbackRunId).toBe("run-fallback");
  expect(direct.run.id).toBe("run-fallback");
  expect(fetch.mock.calls[1]?.[0]).toBe("/api/runs/run%2F%23/inputs/inp%2F1/fallback");
  expect(fetch.mock.calls[1]?.[1]?.method).toBe("POST");

  const affectedKeys = [
    workKeys.runInputs(ws, id),
    workKeys.run(ws, id),
    workKeys.run(ws, "run-fallback"),
    workKeys.runs(ws),
    workKeys.issueRuns(ws, "issue"),
  ];
  const untouchedKeys = [workKeys.runInputs(ws, "other"), workKeys.runs("other")];
  for (const key of [...affectedKeys, ...untouchedKeys]) client.setQueryData(key, "before");

  await useFallbackRunInput(api, ws).mutateAsync({ runId: id, inputId: "inp/1" });
  for (const key of affectedKeys) expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  for (const key of untouchedKeys) expect(client.getQueryState(key)?.isInvalidated).toBe(false);

  const listSpy = vi.fn<ApiClient["listRunInputs"]>().mockResolvedValue({ inputs: [] });
  await expect(listRunInputs({ listRunInputs: listSpy }, id)).resolves.toEqual({ inputs: [] });
  expect(listSpy).toHaveBeenCalledWith(id, undefined);
});

const receipt = {
  recorded_at: "2026-11-28T10:00:00Z",
  execution: {
    run_mode: "rpc", model: "claude-sonnet-4-5", thinking_level: "medium", has_instructions: true,
    session_requested: false, custom_args_count: 0, env_var_keys: ["FOO_ENV", "LOG_LEVEL"],
  },
  issue: { identifier: "BAT-12", title: "Fix bug", status_key: "in_progress", priority: "high" },
  project: { id: "project", name: "Baton", resources: [
    { id: "resource", kind: "local_directory", label: "Baton 本地仓库", mode: "worktree" },
  ] },
  workflow_step: { status_key: "in_review", has_instructions: true, next_status_key: "done", back_status_key: "in_progress" },
  squad: { id: "squad", name: "Core Team", mode: "leader_dispatch", role: "leader", is_guest: false,
    has_instructions: true, member_count: 3 },
  skills: [{ id: "skill", name: "go-testing", file_count: 2 }],
  mcp_servers: [{ name: "github", scope: "workspace", transport: "http", env_keys: [], header_keys: ["Authorization"] }],
  bundled_inputs_count: 1,
  inputs_truncated: false,
  daemon_ack: { received_at: "2026-11-28T10:00:01Z", workspace_strategy: "local_worktree",
    worktree_branch: "baton/bat-12-abc123", staged_skill_count: 1, session_resumed: false },
};
const receiptView = {
  recordedAt: "2026-11-28T10:00:00Z",
  execution: {
    runMode: "rpc", model: "claude-sonnet-4-5", thinkingLevel: "medium", hasInstructions: true,
    sessionRequested: false, customArgsCount: 0, envVarKeys: ["FOO_ENV", "LOG_LEVEL"],
  },
  issue: { identifier: "BAT-12", title: "Fix bug", statusKey: "in_progress", priority: "high" },
  project: { id: "project", name: "Baton", resources: [
    { id: "resource", kind: "local_directory", label: "Baton 本地仓库", mode: "worktree" },
  ] },
  workflowStep: { statusKey: "in_review", hasInstructions: true, nextStatusKey: "done", backStatusKey: "in_progress" },
  squad: { id: "squad", name: "Core Team", mode: "leader_dispatch", role: "leader", isGuest: false,
    hasInstructions: true, memberCount: 3 },
  skills: [{ id: "skill", name: "go-testing", fileCount: 2 }],
  mcpServers: [{ name: "github", scope: "workspace", transport: "http", envKeys: [], headerKeys: ["Authorization"] }],
  bundledInputsCount: 1,
  inputsTruncated: false,
  daemonAck: { receivedAt: "2026-11-28T10:00:01Z", workspaceStrategy: "local_worktree",
    worktreeBranch: "baton/bat-12-abc123", stagedSkillCount: 1, sessionResumed: false },
  previousFailure: null,
  verificationResults: [],
};

test("parses a full run context receipt into camelCase", () => {
  expect(RunSchema.parse({ ...run, context_receipt: receipt })).toEqual({ ...runView, contextReceipt: receiptView });
});

test.each([undefined, null])("treats a %s context receipt as null", contextReceipt => {
  expect(RunSchema.parse({ ...run, context_receipt: contextReceipt }).contextReceipt).toBeNull();
});

test("keeps nullable receipt sections null and defaults missing lists", () => {
  expect(RunContextReceiptSchema.parse({
    ...receipt, skills: undefined, mcp_servers: undefined, issue: null, project: null, workflow_step: null, squad: null, daemon_ack: null,
    execution: { ...receipt.execution, env_var_keys: null },
  })).toEqual({
    ...receiptView, issue: null, project: null, workflowStep: null, squad: null, daemonAck: null,
    skills: [], mcpServers: [], execution: { ...receiptView.execution, envVarKeys: [] },
  });
});

test("falls back to unknown for future receipt enum values", () => {
  const parsed = RunContextReceiptSchema.parse({
    ...receipt,
    execution: { ...receipt.execution, run_mode: "stream" },
    project: { ...receipt.project, resources: [
      { id: "future", kind: "bucket", label: "Future", mode: "mirror" },
      { id: "repo", kind: "repository", label: "Repo", mode: "" },
    ] },
    squad: { ...receipt.squad, mode: "swarm", role: "observer" },
    mcp_servers: [
      { ...receipt.mcp_servers[0], scope: "global", transport: "grpc" },
      { ...receipt.mcp_servers[0], name: "sse-server", transport: "sse" },
    ],
    daemon_ack: { ...receipt.daemon_ack, workspace_strategy: "container" },
  });
  expect(parsed.execution.runMode).toBe("unknown");
  expect(parsed.project?.resources).toEqual([
    { id: "future", kind: "unknown", label: "Future", mode: "unknown" },
    { id: "repo", kind: "repository", label: "Repo", mode: null },
  ]);
  expect(parsed.squad).toMatchObject({ mode: "unknown", role: "unknown" });
  expect(parsed.mcpServers[0]).toMatchObject({ scope: "unknown", transport: "unknown" });
  expect(parsed.mcpServers[1]).toMatchObject({ name: "sse-server", transport: "sse" });
  expect(parsed.daemonAck?.workspaceStrategy).toBe("unknown");
});

test("a verification result carries whether its done check passed before the work, and defaults to false", () => {
  const wire = { name: "lint", passed: true, source: "issue" };
  expect(VerificationCheckResultSchema.parse({ ...wire, passed_at_baseline: true }).passedAtBaseline).toBe(true);
  for (const flag of [false, null]) {
    expect(VerificationCheckResultSchema.parse({ ...wire, passed_at_baseline: flag }).passedAtBaseline).toBe(false);
  }
  expect(VerificationCheckResultSchema.parse(wire).passedAtBaseline).toBe(false);
});

test("RunSchema and RunContextReceiptSchema parse verification_results and verification fields", () => {
  const wireCheck = {
    name: "unit-tests",
    passed: false,
    exit_code: 1,
    duration_ms: 4200,
    attempt: 2,
    output_snippet: "FAIL packages/core",
  };
  const expectedCheck = {
    name: "unit-tests",
    passed: false,
    exitCode: 1,
    durationMs: 4200,
    attempt: 2,
    outputSnippet: "FAIL packages/core",
    fromIssue: false,
    baseline: false,
    passedAtBaseline: false,
  };

  expect(RunSchema.parse({ ...run, verification_results: [wireCheck] }).verificationResults).toEqual([expectedCheck]);
  expect(RunSchema.parse({ ...run, verification: [wireCheck] }).verificationResults).toEqual([expectedCheck]);
  expect(RunContextReceiptSchema.parse({ ...receipt, verification: [wireCheck] }).verificationResults).toEqual([expectedCheck]);

  const fromReceipt = RunSchema.parse({
    ...run,
    context_receipt: { ...receipt, verification_results: [wireCheck] },
  });
  expect(fromReceipt.contextReceipt?.verificationResults).toEqual([expectedCheck]);
  expect(fromReceipt.verificationResults).toEqual([expectedCheck]);

  const withPrevFailure = RunContextReceiptSchema.parse({
    ...receipt,
    previous_failure: {
      run_id: "run-prev-1",
      repeated: true,
      checks: [{ name: "compile-gate", passed: false, exit_code: 2, output_snippet: "undefined: MissingSymbol", source: "issue" }],
      changed_files: ["main.go", "main_test.go"],
    },
  });
  expect(withPrevFailure.previousFailure).toEqual({
    runId: "run-prev-1",
    repeated: true,
    checks: [{
      name: "compile-gate",
      passed: false,
      exitCode: 2,
      durationMs: 0,
      attempt: 1,
      outputSnippet: "undefined: MissingSymbol",
      fromIssue: true,
      baseline: false,
      passedAtBaseline: false,
    }],
    changedFiles: ["main.go", "main_test.go"],
  });

  // Abnormal/partial server payload degrades missing optional fields safely.
  expect(RunContextReceiptSchema.parse({
    ...receipt,
    previous_failure: { run_id: "run-prev-2", repeated: null, checks: null, changed_files: null },
  }).previousFailure).toEqual({
    runId: "run-prev-2",
    repeated: false,
    checks: [],
    changedFiles: [],
  });
});

test("pending runs parse wait reasons and blocker references with a fallback for new reasons", () => {
  expect(RunSchema.parse({ ...run, wait_reason: "working_directory", wait_issue_identifier: "BAT-12" }))
    .toMatchObject({ waitReason: "working_directory", waitIssueIdentifier: "BAT-12" });
  expect(RunSchema.parse({ ...run, wait_reason: "future" }).waitReason).toBe("unknown");
  expect(RunSchema.parse(run).waitReason).toBeUndefined();
});

test("RunSchema parses pr_url and advanced trigger_kind and squad modes", () => {
  expect(RunSchema.parse({ ...run, pr_url: "https://github.com/acme/repo/pull/42" }).prUrl)
    .toBe("https://github.com/acme/repo/pull/42");
  expect(RunSchema.parse({ ...run, pr_url: null }).prUrl).toBe("");
  for (const kind of ["squad_parallel", "squad_synthesis", "squad_review", "ci_fix", "custom_future"] as const) {
    expect(RunSchema.parse({ ...run, trigger_kind: kind }).triggerKind).toBe(kind);
  }
  for (const mode of ["parallel_review", "maker_checker"] as const) {
    const parsedReceipt = RunContextReceiptSchema.parse({
      ...receipt,
      squad: { ...receipt.squad, mode },
    });
    expect(parsedReceipt.squad?.mode).toBe(mode);
  }
});

test("RunSchema parses failover routing metadata and failover trigger kind", () => {
  expect(knownRunTriggerKinds).toContain("failover");
  const routed = RunSchema.parse({
    ...run,
    trigger_kind: "failover",
    route_index: 2,
    routed_from_run_id: "run-origin",
    route_reason: "quota_exceeded",
    effective_model: "gpt-5.4",
  });
  expect(routed).toMatchObject({
    triggerKind: "failover",
    routeIndex: 2,
    routedFromRunId: "run-origin",
    routeReason: "quota_exceeded",
    effectiveModel: "gpt-5.4",
  });
});

test("RunCompareSchema and runCompareQueryOptions parse side-by-side comparison payload", async () => {
  const wireCompare = {
    left: {
      run_id: "run-1",
      status: "failed",
      agent_id: "agent-1",
      runtime_id: "rt-1",
      cli_kind: "claude",
      model: "claude-sonnet-4-5",
      route_index: 0,
      route_reason: "",
      routed_from_run_id: null,
      duration_ms: 12000,
      total_tokens: 4000,
      cost_usd: 0.08,
      tool_call_count: 5,
      error_count: 1,
      verification_passed: 0,
      verification_total: 2,
      diff_additions: 10,
      diff_deletions: 2,
      diff_files: 1,
      final_text: "Hit quota limit",
      tool_sequence: ["read", "edit"],
    },
    right: {
      run_id: "run-2",
      status: "completed",
      agent_id: "agent-1",
      runtime_id: "rt-2",
      cli_kind: "codex",
      model: "gpt-5.4",
      route_index: 1,
      route_reason: "quota_exceeded",
      routed_from_run_id: "run-1",
      duration_ms: 9500,
      total_tokens: 3200,
      cost_usd: 0.05,
      tool_call_count: 4,
      error_count: 0,
      verification_passed: 2,
      verification_total: 2,
      diff_additions: 15,
      diff_deletions: 3,
      diff_files: 2,
      final_text: "All tests pass",
      tool_sequence: ["read", "test"],
    },
    deltas: {
      duration_ms: -2500,
      total_tokens: -800,
      cost_usd: -0.03,
      tool_call_count: -1,
    },
    tool_diff: [
      { op: "same", tool: "read" },
      { op: "removed", tool: "edit" },
      { op: "added", tool: "test" },
      { op: "future_op", tool: "mystery" },
    ],
  };

  const parsed = RunCompareSchema.parse(wireCompare);
  expect(parsed.left).toMatchObject({ runId: "run-1", cliKind: "claude", routeIndex: 0, toolSequence: ["read", "edit"] });
  expect(parsed.right).toMatchObject({
    runId: "run-2",
    cliKind: "codex",
    routeIndex: 1,
    routeReason: "quota_exceeded",
    routedFromRunId: "run-1",
    verificationPassed: 2,
    verificationTotal: 2,
  });
  expect(parsed.deltas).toEqual({ durationMs: -2500, totalTokens: -800, costUsd: -0.03, toolCallCount: -1 });
  expect(parsed.toolDiff).toEqual([
    { op: "same", tool: "read" },
    { op: "removed", tool: "edit" },
    { op: "added", tool: "test" },
    { op: "unknown", tool: "mystery" },
  ]);

  const fetch = vi.fn<typeof globalThis.fetch>(async (input) => {
    expect(String(input)).toBe("https://baton.test/api/runs/compare?left=run%2F1&right=run%2F2");
    return Response.json(wireCompare);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws });
  await expect(client.fetchQuery(runCompareQueryOptions(api, ws, "run/1", "run/2"))).resolves.toEqual(parsed);
});
