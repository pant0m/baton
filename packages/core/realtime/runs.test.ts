import { QueryClient, QueryObserver, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { applyRealtimeEvents, createApiClient, resyncAfterReconnect, runEventsQueryOptions, workKeys, type ApiClient } from "../index";

const ws = "ws";
const id = "run";
const issue = "issue";
const changed = {
  workspace_id: ws, type: "run:changed", actor: null,
  payload: { id, issue_id: issue, agent_id: "agent", runtime_id: null, status: "failed" },
};
const created = {
  workspace_id: ws, type: "run_event:created", actor: null, payload: { run_id: id, seq: 1 },
};
const detail = workKeys.run(ws, id);
const issueRuns = workKeys.issueRuns(ws, issue);
const commentPreview = workKeys.commentRoutingPreview(ws, issue, "Please continue");
const activities = workKeys.activities(ws, issue);
const events = workKeys.runEvents(ws, id);
const usage = workKeys.runUsage(ws, id);
const alias = workKeys.issueRuns(ws, "APP-1");
const filtered = workKeys.runs(ws, { agentId: "agent" });
const general = workKeys.runs(ws);
const keys = [
  detail, usage, events, issueRuns, alias, activities, general, filtered, commentPreview,
  workKeys.run(ws, "other"), workKeys.runUsage(ws, "other"), workKeys.runEvents(ws, "other"),
  workKeys.activities(ws, "other"), workKeys.run("other", id), workKeys.issueRuns("other", issue),
  workKeys.commentRoutingPreview("other", issue, "Please continue"), workKeys.commentRoutingPreview(ws, "other", "Please continue"),
];

let client: QueryClient;
beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
});
afterEach(() => client.clear());

test.each<[typeof changed | typeof created, QueryKey[]]>([
  [changed, [detail, usage, issueRuns, alias, activities, general, filtered, commentPreview]],
  [created, [usage, events]],
])("$type invalidates the relevant run and issue caches in the matching workspace", (event, expected) => {
  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [{ ...event, workspace_id: "other" }]);
  expect(keys.some(key => client.getQueryState(key)?.isInvalidated)).toBe(false);
  applyRealtimeEvents(client, ws, [event]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual(expected);
});

test.each([
  [changed, detail], [changed, issueRuns], [changed, activities], [changed, usage],
  [created, usage],
] as const)("$type restarts a targeted imperative read once per batch", async (event, queryKey) => {
  let finishInitial!: (value: string) => void;
  const queryFn = vi.fn<() => Promise<string>>()
    .mockReturnValueOnce(new Promise(resolve => { finishInitial = resolve; })).mockResolvedValue("fresh");
  const pending = client.fetchQuery({ queryKey, queryFn });
  applyRealtimeEvents(client, ws, [event, event]);
  finishInitial("stale");
  await expect(pending).resolves.toBe("fresh");
  expect(queryFn).toHaveBeenCalledTimes(2);
});

test("run changes restart observed list reads and leave unobserved broad reads in flight", async () => {
  let finishUnobserved!: (value: string) => void;
  let finishAlias!: (value: string) => void;
  let finishFiltered!: (value: string) => void;
  const unobservedRead = new Promise<string>(resolve => { finishUnobserved = resolve; });
  const initialAlias = new Promise<string>(resolve => { finishAlias = resolve; });
  const initialFiltered = new Promise<string>(resolve => { finishFiltered = resolve; });
  const unobservedFn = vi.fn(() => unobservedRead);
  const aliasFn = vi.fn<() => Promise<string>>().mockReturnValueOnce(initialAlias).mockResolvedValue("alias");
  const filteredFn = vi.fn<() => Promise<string>>().mockReturnValueOnce(initialFiltered).mockResolvedValue("filtered");
  const aliasObserver = new QueryObserver(client, { queryKey: alias, queryFn: aliasFn });
  const filteredObserver = new QueryObserver(client, { queryKey: filtered, queryFn: filteredFn });
  const unsubscribeAlias = aliasObserver.subscribe(() => {});
  const unsubscribeFiltered = filteredObserver.subscribe(() => {});
  try {
    const unobserved = client.fetchQuery({ queryKey: general, queryFn: unobservedFn });
    applyRealtimeEvents(client, ws, [changed, changed]);
    expect(client.getQueryState(general)?.isInvalidated).toBe(true);
    finishAlias("stale");
    finishFiltered("stale");
    finishUnobserved("original");
    await expect(unobserved).resolves.toBe("original");
    await vi.waitFor(() => {
      expect(aliasObserver.getCurrentResult().data).toBe("alias");
      expect(filteredObserver.getCurrentResult().data).toBe("filtered");
    });
    expect(aliasFn).toHaveBeenCalledTimes(2);
    expect(filteredFn).toHaveBeenCalledTimes(2);
    expect(unobservedFn).toHaveBeenCalledOnce();
  } finally {
    unsubscribeAlias();
    unsubscribeFiltered();
  }
});

test("a purged transcript drops the run's cached events, while other run changes keep them", () => {
  const cached = { events: [{ seq: 1, kind: "message", payload: null, createdAt: "2026-12-01T00:00:00Z" }], hasMore: false, nextAfterSeq: 1 };
  const chatLog = workKeys.chatRunEvents(ws, "chat", id);
  const kept = [workKeys.runEvents(ws, "other"), workKeys.chatRunEvents(ws, "chat", "other"), workKeys.runEvents("other", id)];
  for (const key of [events, chatLog, ...kept]) client.setQueryData(key, cached);
  applyRealtimeEvents(client, ws, [changed]);
  expect(client.getQueryData(events)).toEqual(cached);
  applyRealtimeEvents(client, ws, [{ ...changed, payload: { ...changed.payload, status: "completed", transcript_purged: true } }]);
  expect(client.getQueryData(events)).toBeUndefined();
  expect(client.getQueryData(chatLog)).toBeUndefined();
  for (const key of kept) expect(client.getQueryData(key)).toEqual(cached);
});

test("realtime events and reconnect append log pages from the cached sequence", async () => {
  const listRunEvents = vi.fn<ApiClient["listRunEvents"]>();
  const addEvent = (seq: number, hasMore = false) =>
    listRunEvents.mockResolvedValueOnce({
      events: [{ seq, kind: "message", payload: null, createdAt: "2026-11-27T01:00:00Z" }],
      hasMore, nextAfterSeq: seq,
    });
  addEvent(1);
  addEvent(2);
  addEvent(3, true);
  addEvent(4);
  const api = { ...createApiClient({ baseUrl: "" }), listRunEvents };
  const options = runEventsQueryOptions(api, ws, id);
  const observer = new QueryObserver(client, options);
  const unsubscribe = observer.subscribe(() => {});
  try {
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.nextAfterSeq).toBe(1));
    applyRealtimeEvents(client, ws, [{ ...created, payload: { run_id: id, seq: 2 } }]);
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.nextAfterSeq).toBe(2));
    await resyncAfterReconnect(client, ws);
    expect(observer.getCurrentResult().data?.events.map(({ seq }) => seq)).toEqual([1, 2, 3, 4]);
    expect(listRunEvents.mock.calls.map(([, input]) => input?.afterSeq)).toEqual([0, 1, 2, 3]);
  } finally {
    unsubscribe();
  }
});

test("busy notifications allow a pending drain to finish before fetching its tail", async () => {
  const page = (seq: number, hasMore = false) => ({
    events: [{ seq, kind: "message", payload: null, createdAt: "2026-11-27T01:00:00Z" }],
    hasMore, nextAfterSeq: seq,
  });
  let finishSecond!: (value: ReturnType<typeof page>) => void;
  const listRunEvents = vi.fn<ApiClient["listRunEvents"]>()
    .mockResolvedValueOnce(page(1, true))
    .mockReturnValueOnce(new Promise(resolve => { finishSecond = resolve; }))
    .mockResolvedValueOnce(page(3));
  const api = { ...createApiClient({ baseUrl: "" }), listRunEvents };
  const observer = new QueryObserver(client, runEventsQueryOptions(api, ws, id));
  const unsubscribe = observer.subscribe(() => {});
  try {
    await vi.waitFor(() => expect(listRunEvents).toHaveBeenCalledTimes(2));
    applyRealtimeEvents(client, ws, [created]);
    await Promise.resolve();
    applyRealtimeEvents(client, ws, [{ ...created, payload: { run_id: id, seq: 3 } }]);
    expect(listRunEvents).toHaveBeenCalledTimes(2);
    expect(listRunEvents.mock.calls[1]?.[2]?.signal?.aborted).toBe(false);
    finishSecond(page(2));
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.events.map(event => event.seq)).toEqual([1, 2, 3]));
    expect(listRunEvents.mock.calls.map(([, input]) => input?.afterSeq)).toEqual([0, 1, 2]);
  } finally {
    unsubscribe();
  }
});

test("run events refresh workload and issue usage while chat events refresh only workload", () => {
  const workload = workKeys.agentWorkload(ws);
  const issueUsage = workKeys.issueUsage(ws, issue);
  client.setQueryData(workload, []);
  client.setQueryData(issueUsage, {});
  applyRealtimeEvents(client, ws, [{ ...changed, payload: { ...changed.payload, scope: "chat", chat_id: "chat" } }]);
  expect(client.getQueryState(workload)?.isInvalidated).toBe(true);
  expect(client.getQueryState(issueUsage)?.isInvalidated).toBe(false);
  applyRealtimeEvents(client, ws, [changed]);
  expect(client.getQueryState(issueUsage)?.isInvalidated).toBe(true);
});

test("runtime events refresh the workload and pending run reasons without invalidating completed details", () => {
  const queued = workKeys.run(ws, "queued");
  const finished = workKeys.run(ws, "finished");
  const workload = workKeys.agentWorkload(ws);
  client.setQueryData(queued, { status: "queued" });
  client.setQueryData(finished, { status: "completed" });
  client.setQueryData(workload, []);
  client.setQueryData(issueRuns, []);
  applyRealtimeEvents(client, ws, [{ workspace_id: ws, type: "runtime:changed", actor: null, payload: { id: "runtime" } }]);
  expect(client.getQueryState(queued)?.isInvalidated).toBe(true);
  expect(client.getQueryState(workload)?.isInvalidated).toBe(true);
  expect(client.getQueryState(issueRuns)?.isInvalidated).toBe(true);
  expect(client.getQueryState(finished)?.isInvalidated).toBe(false);
});

test("issue, run, and squad realtime events invalidate subtask and squad active DAG graphs", () => {
  const subtask = workKeys.issueSubtaskGraph(ws, "parent-1");
  const squad = workKeys.squadActiveGraph(ws, "squad-1");
  const otherSquad = workKeys.squadActiveGraph(ws, "squad-2");
  const foreignSubtask = workKeys.issueSubtaskGraph("other", "parent-1");

  const reset = () => {
    for (const key of [subtask, squad, otherSquad, foreignSubtask]) client.setQueryData(key, "initial");
  };

  reset();
  applyRealtimeEvents(client, ws, [{ workspace_id: ws, type: "issue:updated", actor: null, payload: { id: "sub-1" } }]);
  expect([
    client.getQueryState(subtask)?.isInvalidated,
    client.getQueryState(squad)?.isInvalidated,
    client.getQueryState(foreignSubtask)?.isInvalidated,
  ]).toEqual([true, true, false]);

  reset();
  applyRealtimeEvents(client, ws, [changed]);
  expect([
    client.getQueryState(subtask)?.isInvalidated,
    client.getQueryState(squad)?.isInvalidated,
    client.getQueryState(foreignSubtask)?.isInvalidated,
  ]).toEqual([true, true, false]);

  reset();
  applyRealtimeEvents(client, ws, [{ workspace_id: ws, type: "squad:changed", actor: null, payload: { id: "squad-1" } }]);
  expect([
    client.getQueryState(squad)?.isInvalidated,
    client.getQueryState(otherSquad)?.isInvalidated,
    client.getQueryState(subtask)?.isInvalidated,
  ]).toEqual([true, false, false]);
});

test("a finished issue run refreshes the issue detail, which carries done check results", () => {
  const issueDetail = workKeys.issue(ws, issue);
  for (const status of ["running", "completed"] as const) {
    client.setQueryData(issueDetail, { id: issue, identifier: "APP-1" });
    applyRealtimeEvents(client, ws, [{ ...changed, payload: { ...changed.payload, status } }]);
    expect(client.getQueryState(issueDetail)?.isInvalidated).toBe(status === "completed");
    client.clear();
  }
});
