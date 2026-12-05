// @vitest-environment node
import { InfiniteQueryObserver, MutationObserver, QueryClient, QueryObserver, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  ApiError, authKeys, applyRealtimeEvents, boardColumnQueryOptions, commentsQueryOptions, CommentSchema, createApiClient, createRealtimeBatcher, createRealtimeSocket, IssueDetailSchema,
  issueQueryOptions,
  projectQueryOptions, ProjectSchema, resyncAfterReconnect, useMoveIssueMutation, workKeys, type RealtimeEvent, type RealtimeStatus,
} from "../index";

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

const ws = "a0a3d76d-4d83-4dda-84b0-f1cf453f0890";
const another = "b5164fb8-468e-4199-92e4-c5abf49f8abe";
const time = "2026-11-27T01:00:00Z";
const actor = { id: "member", type: "member" };
const issue = {
  id: "issue", identifier: "BAT-1", number: 1, title: "Issue", description: "", status_key: "todo", priority: "none",
  assignee: null, creator: actor, project_id: "project", parent_id: "parent", start_date: null, due_date: null,
  position: 0, revision: 1, created_at: time, updated_at: time, sub_issue_count: 0, sub_issue_done_count: 0,
  attachments: [{ id: "file", filename: "notes.txt", content_type: "text/plain", size: 5, url: "/file", created_at: time }],
};
const project = {
  id: "project", name: "Project", icon: "", description: "", status: "in_progress", priority: "none", lead: null,
  start_date: null, target_date: null, workflow_id: "workflow", creator: actor,
  created_at: time, updated_at: time, progress: { done: 1, total: 2, cancelled: 0, percent: 50 },
};
const comment = {
  id: "comment", issue_id: issue.id, root_id: null, reply_to_id: null, author: actor, body: "Note",
  is_note: false, mentions: [], revision: 1, deleted: false, created_at: time, updated_at: time, attachments: [],
};
const event = (type: string, payload: Record<string, unknown>, workspace_id = ws): RealtimeEvent =>
  ({ type, payload, workspace_id, actor: null });

function applyRealtimeEvent(client: QueryClient, wsId: string, incoming: RealtimeEvent) {
  applyRealtimeEvents(client, wsId, [incoming]);
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => {
  vi.useRealTimers();
  client.clear();
  FakeSocket.instances = [];
});

test.each(["member:changed", "issue:updated", "comment:deleted", "run:changed", "project:deleted", "doc:changed", "doc_comment:changed"])(
  "%s refreshes the guest's project-scoped identities in this workspace", async type => {
    client.setQueryData(authKeys.me, { workspaces: [{ id: ws, role: "guest" }] });
    client.setQueryData(workKeys.agents(ws), { agents: [] });
    client.setQueryData(workKeys.agents(another), { agents: [] });
    applyRealtimeEvent(client, ws, event(type, {}));
    await vi.waitFor(() => expect(client.getQueryState(workKeys.agents(ws))?.isInvalidated).toBe(true));
    expect(client.getQueryState(workKeys.agents(another))?.isInvalidated).toBe(false);
  },
);

class FakeSocket {
  static instances: FakeSocket[] = [];
  onopen: (() => void) | null = null;
  onclose: ((event: Pick<CloseEvent, "code">) => void) | null = null;
  onerror: (() => void) | null = null;
  onmessage: ((event: Pick<MessageEvent, "data">) => void) | null = null;
  close = vi.fn();
  constructor(readonly url: string) { FakeSocket.instances.push(this); }
}

function createSocket(random = () => 0.5) {
  vi.useFakeTimers();
  const onStatus = vi.fn<(status: RealtimeStatus) => void>();
  const onEvent = vi.fn();
  const timers = {
    setTimeout: vi.fn((fn: () => void, ms: number) => globalThis.setTimeout(fn, ms)),
    clearTimeout: vi.fn((timer: ReturnType<typeof globalThis.setTimeout>) => globalThis.clearTimeout(timer)),
  };
  const url = `wss://baton.test/api/realtime?workspace_id=${ws}`;
  const socket = createRealtimeSocket({ url, WebSocketImpl: FakeSocket, onStatus, onEvent, timers, random });
  const latest = () => FakeSocket.instances.at(-1)!;
  expect(latest().url).toBe(url);
  return { socket, onStatus, onEvent, latest, timers };
}

test("socket reconnects forever with capped exponential backoff and jitter", () => {
  const { socket, onStatus, latest } = createSocket(() => 0.75);
  for (const [attempt, delay] of [1100, 2200, 4400, 8800, 17600, 30000, 30000].entries()) {
    latest().onclose?.({ code: 1006 });
    vi.advanceTimersByTime(delay - 1);
    expect(FakeSocket.instances).toHaveLength(attempt + 1);
    vi.advanceTimersByTime(1);
    expect(FakeSocket.instances).toHaveLength(attempt + 2);
  }
  latest().onopen?.();
  expect(onStatus.mock.calls.map(([status]) => status)).toEqual([
    "connecting", ...Array.from({ length: 7 }, () => ["closed", "connecting"]).flat(), "open",
  ]);
  latest().onclose?.({ code: 1006 });
  vi.advanceTimersByTime(30000);
  latest().onopen?.();
  expect(onStatus).toHaveBeenLastCalledWith("reconnected");
  socket.close();
});

test("close code 4401 is terminal and clears all timers", () => {
  const { socket, onStatus, latest } = createSocket();
  latest().onopen?.();
  latest().onclose?.({ code: 4401 });
  expect(onStatus.mock.calls.flat()).toEqual(["connecting", "open", "unauthorized"]);
  expect(vi.getTimerCount()).toBe(0);
  vi.advanceTimersByTime(60_000);
  expect(FakeSocket.instances).toHaveLength(1);
  socket.close();
  socket.close();
  expect(onStatus).toHaveBeenLastCalledWith("unauthorized");
});

test("a connection open 30 seconds resets backoff; closing cancels pending reconnect", () => {
  const { socket, latest, onStatus } = createSocket();
  latest().onopen?.();
  latest().onclose?.({ code: 1006 });
  vi.advanceTimersByTime(1000);
  latest().onopen?.();
  vi.advanceTimersByTime(29999);
  latest().onclose?.({ code: 1006 });
  vi.advanceTimersByTime(1999);
  expect(FakeSocket.instances).toHaveLength(2);
  vi.advanceTimersByTime(1);
  latest().onopen?.();
  vi.advanceTimersByTime(30000);
  latest().onclose?.({ code: 1006 });
  vi.advanceTimersByTime(1000);
  expect(FakeSocket.instances).toHaveLength(4);
  latest().onclose?.({ code: 1006 });
  socket.close();
  vi.advanceTimersByTime(60000);
  expect(FakeSocket.instances).toHaveLength(4);
  expect(onStatus).toHaveBeenLastCalledWith("closed");
  expect(vi.getTimerCount()).toBe(0);
});

test("socket ignores malformed frames, reconnects on error and detaches old handlers", () => {
  const { socket, latest, onEvent } = createSocket();
  const first = latest();
  first.onopen?.();
  const valid = event("pin:changed", {});
  for (const data of [42, "not JSON", "null", "[]", JSON.stringify({ ...valid, workspace_id: "bad" }),
    JSON.stringify({ ...valid, actor: { type: "member" } }), JSON.stringify({ ...valid, payload: [] })]) {
    first.onmessage?.({ data });
  }
  expect(onEvent).not.toHaveBeenCalled();
  const receive = first.onmessage;
  first.onmessage?.({ data: JSON.stringify(valid) });
  expect(onEvent).toHaveBeenCalledExactlyOnceWith(valid);
  first.onmessage?.({ data: JSON.stringify({ ...valid, actor: { type: "future", id: "actor" } }) });
  expect(onEvent).toHaveBeenLastCalledWith({ ...valid, actor: { type: "unknown", id: "actor" } });
  first.onerror?.();
  expect(first.close).toHaveBeenCalledOnce();
  receive?.({ data: JSON.stringify(valid) });
  expect(onEvent).toHaveBeenCalledTimes(2);
  vi.advanceTimersByTime(1000);
  const second = latest();
  expect(second).not.toBe(first);
  socket.close();
  expect(second.close).toHaveBeenCalledOnce();
  expect(vi.getTimerCount()).toBe(0);
});

const key = {
  parent: () => workKeys.issue(ws, "parent"),
  parentAlias: () => workKeys.issue(ws, "BAT-2"),
  all: () => workKeys.issues(ws, {}),
  todo: () => workKeys.issues(ws, { statusKey: "todo" }),
  review: () => workKeys.issues(ws, { statusKey: "review" }),
  multi: () => workKeys.issues(ws, { statusKey: ["todo", "review"] }),
  detail: () => workKeys.issue(ws, issue.id),
  alias: () => workKeys.issue(ws, issue.identifier),
  unrelatedDetail: () => workKeys.issue(ws, "unrelated"),
  children: () => workKeys.issueChildren(ws, "parent"),
  thread: () => workKeys.comments(ws, issue.id),
  otherThread: () => workKeys.comments(ws, "other"),
  activities: () => workKeys.activities(ws, issue.id),
  attachments: () => workKeys.issueAttachments(ws, issue.id),
  project: () => workKeys.project(ws, project.id),
  otherProject: () => workKeys.project(ws, "other"),
  projects: () => workKeys.projects(ws),
  resources: () => workKeys.projectResources(ws, project.id),
  statuses: () => workKeys.statuses(ws),
  workflows: () => workKeys.workflows(ws),
  workflow: () => workKeys.workflow(ws, "workflow"),
  pins: () => workKeys.pins(ws),
  otherWorkspace: () => workKeys.pins(another),
};
const lists = [key.all, key.todo, key.review, key.multi];
type Key = () => QueryKey;

function seed() {
  for (const query of Object.values(key)) client.setQueryData(query(), {});
  for (const list of lists) client.setQueryData(list(), { pages: [{ issues: [], nextCursor: null }], pageParams: [null] });
  for (const detail of [key.detail, key.alias]) client.setQueryData(detail(), IssueDetailSchema.parse(issue));
  for (const detail of [key.parent, key.parentAlias]) {
    client.setQueryData(detail(), IssueDetailSchema.parse({ ...issue, id: "parent", identifier: "BAT-2" }));
  }
  client.setQueryData(key.children(), { issues: [], truncated: false });
  client.setQueryData(key.project(), ProjectSchema.parse(project));
  client.setQueryData(key.thread(), { comments: [CommentSchema.parse(comment)], truncated: true });
}

function invalidated() {
  return client.getQueryCache().getAll().filter(query => query.state.isInvalidated).map(query => query.queryKey);
}

function expectInvalidated(keys: Key[]) {
  expect(new Set(invalidated().map(query => JSON.stringify(query)))).toEqual(new Set(keys.map(query => JSON.stringify(query()))));
}

function snapshot() {
  return client.getQueryCache().getAll().map(query => [query.queryHash, query.state]);
}

const issueFamilies = [key.detail, key.alias, key.unrelatedDetail, key.parent, key.parentAlias, key.children, key.activities];

test.each([
  ["issue:deleted", issue.id, key.alias],
  ["project:deleted", project.id, key.project],
] as const)("%s refetches an observed detail and retains its observer", async (type, id, target) => {
  seed();
  const missing = new Error("Not found");
  const read = vi.fn().mockRejectedValue(missing);
  const observer = new QueryObserver(client, { queryKey: target(), queryFn: read });
  const stop = observer.subscribe(() => {});
  try {
    applyRealtimeEvents(client, ws, [event(type, { id })]);
    await vi.waitFor(() => expect(observer.getCurrentResult().error).toBe(missing));
    expect(read).toHaveBeenCalledOnce();
    expect(client.getQueryState(target())?.status).toBe("error");
    if (type === "issue:deleted") expect(client.getQueryState(key.detail())).toBeUndefined();
  } finally {
    stop();
  }
});

test.each([
  ["issue:created", { ...issue, title: "New" }, [...lists, ...issueFamilies, key.project, key.otherProject, key.projects, key.pins]],
  ["issue:updated", { ...issue, title: "Edited", project_id: null }, [...lists, ...issueFamilies, key.project, key.otherProject, key.projects, key.pins]],
  ["issue:deleted", { id: issue.id }, [...lists, ...issueFamilies.filter(entry => entry !== key.detail && entry !== key.alias), key.thread, key.attachments, key.pins, key.projects, key.project, key.otherProject]],
  ["issue_positions:changed", { status_key: "todo" }, [key.all, key.todo, key.multi, ...issueFamilies]],
  ["comment:created", { ...comment, id: "new-comment" }, [key.thread, key.attachments]],
  ["comment:updated", { ...comment, body: "Edited", revision: 2 }, [key.thread, key.attachments]],
  ["comment:deleted", { id: comment.id, issue_id: issue.id, placeholder: true }, [key.thread, key.attachments]],
  ["activity:created", { issue_id: issue.id }, [key.activities]],
  ["issue_attachments:changed", { issue_id: issue.id }, [key.detail, key.alias, key.attachments, key.thread]],
  ["project:created", { ...project, name: "Created" }, [key.project, key.projects, key.pins]],
  ["project:updated", { ...project, name: "Updated" }, [key.project, key.projects, key.pins]],
  ["project:deleted", { id: project.id }, [key.projects, ...lists, key.pins, ...issueFamilies]],
  ["project_resource:changed", { project_id: project.id }, [key.resources]],
  ["issue_status:changed", {}, [key.statuses, key.workflows, key.workflow]],
  ["issue_workflow:changed", {}, [key.workflows, key.workflow, key.projects, key.project, key.otherProject, ...issueFamilies]],
  ["pin:changed", {}, [key.pins]],
] satisfies [string, Record<string, unknown>, Key[]][])("%s is idempotent and invalidates only affected queries", (type, payload, stale) => {
  seed();
  const before = client.getQueriesData({});
  const incoming = event(type, payload);
  applyRealtimeEvent(client, ws, incoming);
  expectInvalidated(stale);
  const removed = type === "issue:deleted" ? [key.detail, key.alias]
    : type === "project:deleted" ? [key.project] : [];
  expect(client.getQueriesData({})).toEqual(before.filter(([queryKey]) =>
    !removed.some(detail => JSON.stringify(detail()) === JSON.stringify(queryKey))));
  const first = snapshot();
  applyRealtimeEvent(client, ws, incoming);
  expect(snapshot()).toEqual(first);
});

test.each([
  ["issue:created", [...lists, ...issueFamilies, key.projects, key.project, key.otherProject, key.pins]],
  ["issue:updated", [...lists, ...issueFamilies, key.projects, key.project, key.otherProject, key.pins]],
  ["issue:deleted", [...lists, ...issueFamilies, key.projects, key.project, key.otherProject, key.pins]],
  ["comment:created", [key.thread, key.otherThread, key.attachments]],
  ["comment:updated", [key.thread, key.otherThread, key.attachments]],
  ["comment:deleted", [key.thread, key.otherThread, key.attachments]],
  ["activity:created", [key.activities]],
  ["issue_attachments:changed", [key.detail, key.alias, key.unrelatedDetail, key.parent, key.parentAlias, key.thread, key.otherThread, key.attachments]],
  ["project:created", [key.projects, key.project, key.otherProject, key.pins]],
  ["project:updated", [key.projects, key.project, key.otherProject, key.pins]],
  ["project:deleted", [key.projects, key.project, key.otherProject, ...lists, key.pins, ...issueFamilies]],
  ["project_resource:changed", [key.resources]],
  ["issue_positions:changed", [...lists, ...issueFamilies]],
] satisfies [string, Key[]][])("%s with an invalid payload invalidates its resource families", (type, stale) => {
  seed();
  expect(() => applyRealtimeEvent(client, ws, event(type, { id: 123 }))).not.toThrow();
  expectInvalidated(stale);
});

test("foreign and unknown events do nothing; reconnect invalidates the complete workspace only", () => {
  seed();
  const initial = snapshot();
  applyRealtimeEvent(client, ws, event("issue:updated", issue, another));
  applyRealtimeEvent(client, ws, event("future", {}));
  expect(snapshot()).toEqual(initial);
  resyncAfterReconnect(client, ws);
  expectInvalidated(Object.values(key).filter(query => query !== key.otherWorkspace));
});

test("twenty issue updates and two position changes refetch each affected observed query once", async () => {
  vi.useFakeTimers();
  seed();
  const affected: Key[] = [...lists, ...issueFamilies,
    key.project, key.otherProject, key.projects, key.pins];
  const observed = Object.values(key).map(getKey => {
    const queryKey = getKey();
    const queryFn = vi.fn(async () => client.getQueryData(queryKey));
    const observer = new QueryObserver(client, { queryKey, queryFn });
    return { getKey, queryFn, stop: observer.subscribe(() => {}) };
  });
  const batch = createRealtimeBatcher({ apply: events => applyRealtimeEvents(client, ws, events) });
  try {
    const parent = { ...issue, id: "parent", identifier: "BAT-2", parent_id: null };
    for (let revision = 2; revision <= 20; revision++) batch.push(event("issue:updated", { ...issue, revision }));
    batch.push(event("issue:updated", parent));
    for (const status_key of ["todo", "review"]) batch.push(event("issue_positions:changed", { status_key }));
    await vi.advanceTimersByTimeAsync(99);
    for (const { queryFn } of observed) expect(queryFn).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    for (const { getKey, queryFn } of observed) {
      expect(queryFn, JSON.stringify(getKey())).toHaveBeenCalledTimes(affected.includes(getKey) ? 1 : 0);
    }
  } finally {
    batch.dispose();
    for (const { stop } of observed) stop();
  }
});

test("a steady event stream flushes 100 ms after each batch starts", () => {
  vi.useFakeTimers();
  const incoming = event("pin:changed", {});
  const elapsed: number[] = [];
  const start = Date.now();
  const apply = vi.fn<(events: readonly RealtimeEvent[]) => void>(() => { elapsed.push(Date.now() - start); });
  const timers = {
    setTimeout: vi.fn((fn: () => void, ms: number) => globalThis.setTimeout(fn, ms)),
    clearTimeout: vi.fn((timer: ReturnType<typeof globalThis.setTimeout>) => globalThis.clearTimeout(timer)),
  };
  const batch = createRealtimeBatcher({ apply, timers });
  for (let i = 0; i < 15; i++) {
    batch.push(incoming);
    vi.advanceTimersByTime(20);
  }
  expect(elapsed).toEqual([100, 200, 300]);
  expect(timers.setTimeout).toHaveBeenCalledTimes(3);
  for (const call of apply.mock.calls) expect(call).toEqual([Array(5).fill(incoming)]);
});

test("flush applies immediately and dispose drops pending events and cancels the timer", () => {
  vi.useFakeTimers();
  const incoming = event("pin:changed", {});
  const apply = vi.fn();
  const batch = createRealtimeBatcher({ apply, delayMs: 20 });
  batch.push(incoming);
  vi.advanceTimersByTime(19);
  expect(apply).not.toHaveBeenCalled();
  batch.flush();
  expect(apply).toHaveBeenCalledExactlyOnceWith([incoming]);
  expect(vi.getTimerCount()).toBe(0);

  batch.push(incoming);
  batch.dispose();
  expect(vi.getTimerCount()).toBe(0);
  batch.push(incoming);
  batch.flush();
  vi.advanceTimersByTime(100);
  expect(vi.getTimerCount()).toBe(0);
  expect(apply).toHaveBeenCalledTimes(1);
});

test("batched issue and position events defer list invalidations until the last pending move and refetch once", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>();
  const api = createApiClient({ baseUrl: "", fetch });
  const options = boardColumnQueryOptions(api, ws, "todo");
  const observer = new InfiniteQueryObserver(client, {
    ...options, initialData: { pages: [{ issues: [IssueDetailSchema.parse(issue)], nextCursor: null }], pageParams: [null] },
  });
  const unsubscribe = observer.subscribe(() => {});
  const deferResponse = () => {
    let respond!: (response: Response) => void;
    const promise = new Promise<Response>(resolve => { respond = resolve; });
    fetch.mockReturnValueOnce(promise);
    return respond;
  };
  const respondToFirst = deferResponse();
  const respondToLast = deferResponse();
  fetch.mockResolvedValueOnce(Response.json({ issues: [issue], next_cursor: null }));
  const move = useMoveIssueMutation(api, ws);
  const variables = { id: issue.id, input: { statusKey: "todo", beforeId: null, afterId: null } };
  const one = move.mutateAsync({ ...variables });
  const two = move.mutateAsync({ ...variables });
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  applyRealtimeEvents(client, ws, [
    event("issue:updated", issue), event("issue_positions:changed", { status_key: "todo" }),
  ]);
  expect(client.getQueryState(options.queryKey)?.isInvalidated).toBe(false);
  applyRealtimeEvents(client, ws, [event("issue_positions:changed", { status_key: "todo" })]);
  expect(fetch).toHaveBeenCalledTimes(1);
  respondToFirst(Response.json({ ...issue, rebalanced: false }));
  await one;
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(client.getQueryState(options.queryKey)?.isInvalidated).toBe(false);
  respondToLast(Response.json({ ...issue, rebalanced: false }));
  await two;
  await vi.waitFor(() => expect(client.getQueryState(options.queryKey)?.fetchStatus).toBe("idle"));
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    "/api/issues/issue/move", "/api/issues/issue/move", "/api/issues?status_key=todo",
  ]);
  unsubscribe();
});

function deferred<T>() {
  let resolve!: (data: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

test.each([true, false])("two activity events supersede an in-flight read (cached: %s)", async cached => {
  const first = deferred<string>();
  const second = deferred<string>();
  const queryFn = vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise).mockResolvedValue("v3");
  const observer = new QueryObserver(client, { queryKey: key.activities(), queryFn, initialData: cached ? "v1" : undefined });
  const stop = observer.subscribe(() => {});
  try {
    if (cached) void observer.refetch();
    applyRealtimeEvent(client, ws, event("activity:created", { issue_id: issue.id }));
    applyRealtimeEvent(client, ws, event("activity:created", { issue_id: issue.id }));
    first.resolve("v1");
    second.resolve("v2");
    await vi.waitFor(() => expect(observer.getCurrentResult().data).toBe("v3"));
    expect(queryFn).toHaveBeenCalledTimes(3);
  } finally {
    stop();
  }
});

test.each(["comment:created", "comment:updated"])("%s refetches the thread and supersedes an older in-flight read", async type => {
  const stale = deferred<Response>();
  const incoming = type === "comment:created" ? { ...comment, id: "new" } : { ...comment, revision: 2, body: "Edited" };
  const latest = type === "comment:created" ? [comment, incoming] : [incoming];
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(Response.json({ comments: latest }));
  const api = createApiClient({ baseUrl: "", fetch });
  const observer = new QueryObserver(client, {
    ...commentsQueryOptions(api, ws, issue.id),
    initialData: { comments: [CommentSchema.parse(comment)], truncated: false },
  });
  const stop = observer.subscribe(() => {});
  try {
    void observer.refetch();
    applyRealtimeEvent(client, ws, event(type, incoming));
    expect(observer.getCurrentResult().data?.comments).toEqual([CommentSchema.parse(comment)]);
    stale.resolve(Response.json({ comments: [comment] }));
    await vi.waitFor(() => {
      expect(observer.getCurrentResult().fetchStatus).toBe("idle");
      expect(observer.getCurrentResult().data?.comments).toEqual(latest.map(row => CommentSchema.parse(row)));
    });
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    stop();
  }
});

test("comment:created supersedes the first thread read", async () => {
  const stale = deferred<Response>();
  const incoming = { ...comment, id: "new" };
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(Response.json({ comments: [comment, incoming] }));
  const api = createApiClient({ baseUrl: "", fetch });
  const options = commentsQueryOptions(api, ws, issue.id);
  const observer = new QueryObserver(client, options);
  const stop = observer.subscribe(() => {});
  try {
    expect(client.getQueryState(options.queryKey)).toMatchObject({ data: undefined, fetchStatus: "fetching" });
    applyRealtimeEvent(client, ws, event("comment:created", incoming));
    stale.resolve(Response.json({ comments: [comment] }));
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.comments.map(row => row.id))
      .toEqual([comment.id, incoming.id]));
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    stop();
  }
});

test("issue:updated supersedes the first issue detail read", async () => {
  const stale = deferred<Response>();
  const newest = { ...issue, title: "Newest", revision: 2 };
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(Response.json(newest));
  const api = createApiClient({ baseUrl: "", fetch });
  const options = issueQueryOptions(api, ws, issue.identifier);
  const observer = new QueryObserver(client, options);
  const stop = observer.subscribe(() => {});
  try {
    expect(client.getQueryState(options.queryKey)).toMatchObject({ data: undefined, fetchStatus: "fetching" });
    applyRealtimeEvent(client, ws, event("issue:updated", newest));
    stale.resolve(Response.json(issue));
    await vi.waitFor(() => expect(observer.getCurrentResult().data).toEqual(IssueDetailSchema.parse(newest)));
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    stop();
  }
});

test("issue_positions:changed supersedes the first issue list read", async () => {
  const stale = deferred<Response>();
  const newest = { ...issue, position: 10 };
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(Response.json({ issues: [newest], next_cursor: null }));
  const api = createApiClient({ baseUrl: "", fetch });
  const options = boardColumnQueryOptions(api, ws, "todo");
  const observer = new InfiniteQueryObserver(client, options);
  const stop = observer.subscribe(() => {});
  try {
    expect(client.getQueryState(options.queryKey)).toMatchObject({ data: undefined, fetchStatus: "fetching" });
    applyRealtimeEvent(client, ws, event("issue_positions:changed", { status_key: "todo" }));
    stale.resolve(Response.json({ issues: [issue], next_cursor: null }));
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.pages[0]?.issues[0]?.position).toBe(10));
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    stop();
  }
});

test.each([
  ["fetchQuery", issue.id],
  ["ensureQueryData", issue.id],
  ["fetchQuery", issue.identifier],
] as const)(
  "%s for %s resolves with the fresh issue detail when an event supersedes its first read", async (load, ref) => {
    const stale = deferred<Response>();
    const newest = { ...issue, title: "Newest", revision: 2 };
    const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(stale.promise)
      .mockResolvedValueOnce(Response.json(newest));
    const api = createApiClient({ baseUrl: "", fetch });
    const options = issueQueryOptions(api, ws, ref);
    const pending = load === "fetchQuery" ? client.fetchQuery(options) : client.ensureQueryData(options);
    expect(client.getQueryState(options.queryKey)).toMatchObject({ data: undefined, fetchStatus: "fetching" });
    applyRealtimeEvent(client, ws, event("issue:updated", newest));
    stale.resolve(Response.json(issue));
    await expect(pending).resolves.toEqual(IssueDetailSchema.parse(newest));
    expect(fetch).toHaveBeenCalledTimes(2);
  },
);

test.each([
  ["issue_positions:changed", { status_key: "todo" }],
  ["issue:updated", { ...issue, id: "other", identifier: "BAT-9" }],
] as const)("%s marks an unrelated imperative detail stale without restarting it", async (type, payload) => {
  const response = deferred<Response>();
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValue(response.promise);
  const api = createApiClient({ baseUrl: "", fetch });
  const options = issueQueryOptions(api, ws, issue.id);
  const pending = client.fetchQuery(options);

  applyRealtimeEvent(client, ws, event(type, payload));

  expect(client.getQueryState(options.queryKey)).toMatchObject({ isInvalidated: true, fetchStatus: "fetching" });
  expect(fetch).toHaveBeenCalledOnce();
  response.resolve(Response.json(issue));
  await expect(pending).resolves.toEqual(IssueDetailSchema.parse(issue));
  expect(fetch).toHaveBeenCalledOnce();
});

test("issue_positions:changed restarts an observed detail's first read", async () => {
  const stale = deferred<Response>();
  const newest = { ...issue, position: 10 };
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(Response.json(newest));
  const api = createApiClient({ baseUrl: "", fetch });
  const observer = new QueryObserver(client, issueQueryOptions(api, ws, issue.id));
  const stop = observer.subscribe(() => {});
  try {
    applyRealtimeEvent(client, ws, event("issue_positions:changed", { status_key: "todo" }));
    stale.resolve(Response.json(issue));
    await vi.waitFor(() => expect(observer.getCurrentResult().data).toEqual(IssueDetailSchema.parse(newest)));
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    stop();
  }
});

test.each([
  ["project detail", false, key.project],
  ["issue list", false, key.todo],
  ["project detail", true, key.project],
  ["issue list", true, key.todo],
] as const)("issue:updated invalidates an in-flight %s (observed: %s)", async (_, observed, keyFor) => {
  const queryKey = keyFor();
  const stale = deferred<string>();
  const fresh = deferred<string>();
  const queryFn = vi.fn<() => Promise<string>>().mockReturnValueOnce(stale.promise).mockReturnValueOnce(fresh.promise);
  const options = { queryKey, queryFn };
  const pending = client.fetchQuery(options);
  const stop = observed ? new QueryObserver(client, options).subscribe(() => {}) : undefined;
  try {
    applyRealtimeEvent(client, ws, event("issue:updated", { id: issue.id }));
    expect(client.getQueryState(queryKey)).toMatchObject({ isInvalidated: true, fetchStatus: "fetching" });
    stale.resolve("old");
    fresh.resolve("new");
    await expect(pending).resolves.toBe(observed ? "new" : "old");
    expect(queryFn).toHaveBeenCalledTimes(observed ? 2 : 1);
  } finally {
    stop?.();
  }
});

test("an ID-only issue delete supersedes a first read of the cached identifier", async () => {
  const stale = deferred<Response>();
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(Response.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 }));
  const api = createApiClient({ baseUrl: "", fetch });
  client.setQueryData(key.detail(), IssueDetailSchema.parse(issue));
  const pending = client.fetchQuery(issueQueryOptions(api, ws, issue.identifier));

  applyRealtimeEvent(client, ws, event("issue:deleted", { id: issue.id }));

  expect(client.getQueryState(key.detail())).toBeUndefined();
  stale.resolve(Response.json(issue));
  await expect(pending).rejects.toMatchObject({ status: 404 });
  expect(fetch).toHaveBeenCalledTimes(2);
});

test.each([
  ["issue:deleted", issue],
  ["project:deleted", project],
] as const)("%s supersedes a pending first read of the deleted detail by ID", async (type, detail) => {
  const stale = deferred<Response>();
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(Response.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 }));
  const api = createApiClient({ baseUrl: "", fetch });
  const pending = type === "issue:deleted"
    ? client.fetchQuery(issueQueryOptions(api, ws, detail.id))
    : client.fetchQuery(projectQueryOptions(api, ws, detail.id));

  applyRealtimeEvent(client, ws, event(type, { id: detail.id }));

  stale.resolve(Response.json(detail));
  await expect(pending).rejects.toMatchObject({ status: 404, code: "not_found" });
  expect(fetch.mock.calls.map(([, init]) => init?.method)).toEqual(["GET", "GET"]);
});

test.each([
  ["issue:deleted", false, issue.id, key.detail, IssueDetailSchema.parse(issue)],
  ["project:deleted", false, project.id, key.project, ProjectSchema.parse(project)],
  ["project:deleted", true, project.id, key.project, ProjectSchema.parse(project)],
] as const)("%s replaces a pending refresh with a 404 (late observer: %s)", async (type, observed, id, target, cached) => {
  const queryKey = target();
  const stale = deferred<typeof cached>();
  const replacement = deferred<void>();
  const missing = new ApiError("Not found", { status: 404, code: "not_found" });
  const queryFn = vi.fn<() => Promise<typeof cached>>().mockReturnValueOnce(stale.promise)
    .mockImplementationOnce(async () => {
      await replacement.promise;
      throw missing;
    }).mockRejectedValue(missing);
  const options = { queryKey, queryFn };
  client.setQueryData(queryKey, cached);
  const pending = client.fetchQuery({ ...options, staleTime: 0 });
  applyRealtimeEvent(client, ws, event(type, { id }));
  const observer = observed ? new QueryObserver(client, options) : undefined;
  const stop = observer?.subscribe(() => {});
  try {
    stale.resolve(cached);
    replacement.resolve(undefined);
    await expect(pending).rejects.toBe(missing);
    expect(queryFn).toHaveBeenCalledTimes(2);
    if (observer) {
      expect(observer.getCurrentResult().error).toBe(missing);
      expect(client.getQueryState(queryKey)).toMatchObject({ status: "error", error: missing });
    } else {
      expect(client.getQueryData(queryKey)).toBeUndefined();
      await expect(client.ensureQueryData(options)).rejects.toBe(missing);
      expect(queryFn).toHaveBeenCalledTimes(3);
    }
  } finally {
    stop?.();
  }
});

test("a delete replacement preserves the cache entry when a reconnect read returns 404", async () => {
  const queryKey = key.detail();
  const cached = IssueDetailSchema.parse(issue);
  const stale = deferred<typeof cached>();
  const deleted = deferred<typeof cached>();
  const missing = new ApiError("Not found after reconnect", { status: 404, code: "not_found" });
  const queryFn = vi.fn<() => Promise<typeof cached>>().mockReturnValueOnce(stale.promise)
    .mockReturnValueOnce(deleted.promise).mockRejectedValueOnce(missing);
  client.setQueryData(queryKey, cached);
  const pending = client.fetchQuery({ queryKey, queryFn, staleTime: 0 });

  applyRealtimeEvent(client, ws, event("issue:deleted", { id: issue.id }));
  expect(queryFn).toHaveBeenCalledTimes(2);
  const resync = resyncAfterReconnect(client, ws);

  stale.resolve(cached);
  deleted.resolve(cached);
  await expect(pending).rejects.toBe(missing);
  await resync;
  expect(queryFn).toHaveBeenCalledTimes(3);
  expect(client.getQueryState(queryKey)).toMatchObject({ status: "error", error: missing });
});

test("reconnect refreshes the workspace during a move and drains issue lists into a fresh read", async () => {
  const moveResponse = deferred<Response>();
  const staleList = deferred<Response>();
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockReturnValueOnce(moveResponse.promise).mockReturnValueOnce(staleList.promise)
    .mockResolvedValueOnce(Response.json({ issues: [{ ...issue, title: "Newest" }], next_cursor: null }));
  const api = createApiClient({ baseUrl: "", fetch });
  const observer = new InfiniteQueryObserver(client, {
    ...boardColumnQueryOptions(api, ws, "todo"),
    initialData: { pages: [{ issues: [IssueDetailSchema.parse(issue)], nextCursor: null }], pageParams: [null] },
  });
  const pinsFn = vi.fn().mockResolvedValue({ pins: ["new"] });
  const pins = new QueryObserver(client, { queryKey: key.pins(), queryFn: pinsFn, initialData: { pins: [] } });
  const stop = observer.subscribe(() => {});
  const stopPins = pins.subscribe(() => {});
  try {
    const move = useMoveIssueMutation(api, ws).mutateAsync({
      id: issue.id, input: { statusKey: "todo", beforeId: null, afterId: null },
    });
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
    const resync = resyncAfterReconnect(client, ws);
    expect(pinsFn).toHaveBeenCalledOnce();
    expect(fetch).toHaveBeenCalledTimes(1);
    await resync;
    void observer.refetch();
    expect(fetch).toHaveBeenCalledTimes(2);
    moveResponse.resolve(Response.json({ ...issue, rebalanced: false }));
    await move;
    staleList.resolve(Response.json({ issues: [issue], next_cursor: null }));
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.pages[0]?.issues[0]?.title).toBe("Newest"));
    expect(fetch).toHaveBeenCalledTimes(3);
  } finally {
    stop();
    stopPins();
  }
});

test("issue-position events supersede an in-flight column refetch when no move is pending", async () => {
  const old = deferred<Response>();
  const stale = deferred<Response>();
  const fetch = vi.fn<typeof globalThis.fetch>().mockReturnValueOnce(old.promise).mockReturnValueOnce(stale.promise)
    .mockResolvedValueOnce(Response.json({ issues: [{ ...issue, title: "Newest" }], next_cursor: null }));
  const api = createApiClient({ baseUrl: "", fetch });
  const observer = new InfiniteQueryObserver(client, {
    ...boardColumnQueryOptions(api, ws, "todo"),
    initialData: { pages: [{ issues: [IssueDetailSchema.parse(issue)], nextCursor: null }], pageParams: [null] },
  });
  const stop = observer.subscribe(() => {});
  try {
    void observer.refetch();
    for (let i = 0; i < 2; i++) applyRealtimeEvent(client, ws, event("issue_positions:changed", { status_key: "todo" }));
    old.resolve(Response.json({ issues: [issue], next_cursor: null }));
    stale.resolve(Response.json({ issues: [{ ...issue, title: "Stale" }], next_cursor: null }));
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.pages[0]?.issues[0]?.title).toBe("Newest"));
    expect(fetch).toHaveBeenCalledTimes(3);
  } finally {
    stop();
  }
});

test("a silent socket closes at 75 seconds and reconnects with the normal backoff", () => {
  const { socket, latest, onStatus, timers } = createSocket();
  const first = latest();
  first.onopen?.();
  vi.advanceTimersByTime(74999);
  expect(first.close).not.toHaveBeenCalled();
  vi.advanceTimersByTime(1);
  expect(first.close).toHaveBeenCalledOnce();
  expect(onStatus).toHaveBeenLastCalledWith("closed");
  expect(timers.setTimeout).toHaveBeenCalledWith(expect.any(Function), 75000);
  vi.advanceTimersByTime(999);
  expect(latest()).toBe(first);
  vi.advanceTimersByTime(1);
  expect(latest()).not.toBe(first);
  latest().onopen?.();
  expect(onStatus.mock.calls.flat()).toEqual(["connecting", "open", "closed", "connecting", "reconnected"]);
  socket.close();
  expect(vi.getTimerCount()).toBe(0);
});

test("all received frames keep the socket alive while only data events reach onEvent", () => {
  const { socket, latest, onEvent } = createSocket();
  const first = latest();
  first.onopen?.();
  const incoming = event("pin:changed", {});
  for (const data of [JSON.stringify(event("ping", {})), "bad JSON", new Uint8Array(), JSON.stringify(incoming)]) {
    vi.advanceTimersByTime(70000);
    first.onmessage?.({ data });
    expect(first.close).not.toHaveBeenCalled();
    expect(FakeSocket.instances).toHaveLength(1);
  }
  expect(onEvent).toHaveBeenCalledExactlyOnceWith(incoming);
  socket.close();
  expect(vi.getTimerCount()).toBe(0);
  vi.advanceTimersByTime(75000);
  expect(FakeSocket.instances).toHaveLength(1);
});

test("a missing WebSocket constructor reports closed without scheduling a retry", () => {
  vi.stubGlobal("WebSocket", undefined);
  vi.useFakeTimers();
  try {
    const onStatus = vi.fn();
    const socket = createRealtimeSocket({ url: "wss://baton.test", onEvent: vi.fn(), onStatus });
    expect(onStatus.mock.calls.flat()).toEqual(["connecting", "closed"]);
    expect(vi.getTimerCount()).toBe(0);
    socket.close();
  } finally {
    vi.unstubAllGlobals();
  }
});

test("out-of-order issue updates leave an observed detail on the server value", async () => {
  const latest = IssueDetailSchema.parse({ ...issue, title: "Server value", revision: 3 });
  const queryFn = vi.fn().mockResolvedValue(latest);
  const observer = new QueryObserver(client, { queryKey: key.alias(), queryFn, initialData: IssueDetailSchema.parse(issue) });
  const stop = observer.subscribe(() => {});
  try {
    for (const revision of [3, 2]) {
      const before = observer.getCurrentResult().data;
      applyRealtimeEvent(client, ws, event("issue:updated", { ...issue, title: "Payload", revision }));
      expect(observer.getCurrentResult().data).toBe(before);
      await vi.waitFor(() => expect(observer.getCurrentResult().fetchStatus).toBe("idle"));
      expect(observer.getCurrentResult().data).toEqual(latest);
    }
    expect(queryFn).toHaveBeenCalledTimes(2);
  } finally {
    stop();
  }
});

test.each([
  ["issue:created", { ...issue, parent_id: null }, key.children],
  ["issue:created", issue, key.detail],
  ["issue:updated", issue, key.activities],
  ["comment:created", comment, key.attachments],
  ["comment:updated", comment, key.attachments],
  ["comment:deleted", { id: comment.id, issue_id: issue.id, placeholder: false }, key.thread],
  ["comment:deleted", { id: comment.id, issue_id: issue.id, placeholder: false }, key.attachments],
  ["project:updated", project, key.project],
  ["issue_attachments:changed", { issue_id: issue.id }, key.attachments],
  ["project:updated", project, key.projects],
  ["project_resource:changed", { project_id: project.id }, key.resources],
  ["issue_status:changed", {}, key.statuses],
  ["issue_status:changed", {}, key.workflow],
  ["issue_workflow:changed", {}, key.otherProject],
  ["pin:changed", {}, key.pins],
] satisfies [string, Record<string, unknown>, Key][])("%s refreshes a subscribed query (%#)", async (type, payload, target) => {
  const queryFn = vi.fn().mockResolvedValue("fresh");
  const observer = new QueryObserver(client, { queryKey: target(), queryFn, initialData: "old" });
  const stop = observer.subscribe(() => {});
  try {
    applyRealtimeEvent(client, ws, event(type, payload));
    expect(observer.getCurrentResult().data).toBe("old");
    await vi.waitFor(() => expect(observer.getCurrentResult().data).toBe("fresh"));
    expect(queryFn).toHaveBeenCalledOnce();
  } finally {
    stop();
  }
});
