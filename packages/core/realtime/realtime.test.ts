// @vitest-environment node
import { InfiniteQueryObserver, MutationObserver, QueryClient, QueryObserver, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  applyRealtimeEvent, boardColumnQueryOptions, commentsQueryOptions, CommentSchema, createApiClient, createRealtimeSocket, IssueDetailSchema,
  ProjectSchema, resyncAfterReconnect, useMoveIssueMutation, workKeys, type CommentList, type RealtimeEvent, type RealtimeStatus,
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
  start_date: null, target_date: null, workflow_id: "workflow", uses_default: true, creator: actor,
  created_at: time, updated_at: time, progress: { done: 1, total: 2, cancelled: 0, percent: 50 },
};
const comment = {
  id: "comment", issue_id: issue.id, root_id: null, reply_to_id: null, author: actor, body: "Note",
  is_note: false, mentions: [], revision: 1, deleted: false, created_at: time, updated_at: time, attachments: [],
};
const event = (type: string, payload: Record<string, unknown>, workspace_id = ws): RealtimeEvent =>
  ({ type, payload, workspace_id, actor: null });

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => {
  vi.useRealTimers();
  client.clear();
  FakeSocket.instances = [];
});

class FakeSocket {
  static instances: FakeSocket[] = [];
  onopen: (() => void) | null = null;
  onclose: (() => void) | null = null;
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
    latest().onclose?.();
    vi.advanceTimersByTime(delay - 1);
    expect(FakeSocket.instances).toHaveLength(attempt + 1);
    vi.advanceTimersByTime(1);
    expect(FakeSocket.instances).toHaveLength(attempt + 2);
  }
  latest().onopen?.();
  expect(onStatus.mock.calls.map(([status]) => status)).toEqual([
    "connecting", ...Array.from({ length: 7 }, () => ["closed", "connecting"]).flat(), "open",
  ]);
  latest().onclose?.();
  vi.advanceTimersByTime(30000);
  latest().onopen?.();
  expect(onStatus).toHaveBeenLastCalledWith("reconnected");
  socket.close();
});

test("a connection open 30 seconds resets backoff; closing cancels pending reconnect", () => {
  const { socket, latest, onStatus } = createSocket();
  latest().onopen?.();
  latest().onclose?.();
  vi.advanceTimersByTime(1000);
  latest().onopen?.();
  vi.advanceTimersByTime(29999);
  latest().onclose?.();
  vi.advanceTimersByTime(1999);
  expect(FakeSocket.instances).toHaveLength(2);
  vi.advanceTimersByTime(1);
  latest().onopen?.();
  vi.advanceTimersByTime(30000);
  latest().onclose?.();
  vi.advanceTimersByTime(1000);
  expect(FakeSocket.instances).toHaveLength(4);
  latest().onclose?.();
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

test.each([
  ["issue:created", { ...issue, title: "New" }, [...lists, key.children, key.parent, key.parentAlias, key.project, key.otherProject, key.projects, key.pins]],
  ["issue:updated", { ...issue, title: "Edited", project_id: null }, [...lists, key.children, key.parent, key.parentAlias, key.project, key.otherProject, key.projects, key.pins]],
  ["issue:deleted", { id: issue.id }, [...lists, key.children, key.pins, key.projects, key.project, key.otherProject]],
  ["issue_positions:changed", { status_key: "todo" }, [key.all, key.todo, key.multi]],
  ["comment:created", { ...comment, id: "new-comment" }, []],
  ["comment:updated", { ...comment, body: "Edited", revision: 2 }, []],
  ["comment:deleted", { id: comment.id, issue_id: issue.id, placeholder: true }, [key.thread]],
  ["activity:created", { issue_id: issue.id }, [key.activities]],
  ["issue_attachments:changed", { issue_id: issue.id }, [key.detail, key.alias, key.attachments, key.thread]],
  ["project:created", project, [key.projects]],
  ["project:updated", { ...project, name: "Updated" }, [key.projects, key.pins]],
  ["project:deleted", { id: project.id }, [key.projects, ...lists, key.pins]],
  ["project_resource:changed", { project_id: project.id }, [key.resources]],
  ["issue_status:changed", {}, [key.statuses, key.workflows, key.workflow]],
  ["issue_workflow:changed", {}, [key.workflows, key.workflow, key.projects, key.project, key.otherProject]],
  ["pin:changed", {}, [key.pins]],
] satisfies [string, Record<string, unknown>, Key[]][])("%s is idempotent and invalidates only affected queries", (type, payload, stale) => {
  seed();
  const oldLists = lists.map(list => client.getQueryData(list()));
  const incoming = event(type, payload);
  applyRealtimeEvent(client, ws, incoming);
  expectInvalidated(stale);
  expect(lists.map(list => client.getQueryData(list()))).toEqual(oldLists);
  switch (type) {
    case "issue:created":
    case "issue:updated":
      expect(client.getQueryData(key.detail())).toEqual(IssueDetailSchema.parse(payload));
      expect(client.getQueryData(key.alias())).toEqual(IssueDetailSchema.parse(payload));
      break;
    case "issue:deleted":
      expect(client.getQueryState(key.detail())).toBeUndefined();
      expect(client.getQueryState(key.alias())).toBeUndefined();
      break;
    case "comment:created":
    case "comment:updated":
      expect(client.getQueryData<CommentList>(key.thread())?.comments).toContainEqual(CommentSchema.parse(payload));
      break;
    case "project:created":
    case "project:updated":
      expect(client.getQueryData(key.project())).toEqual(ProjectSchema.parse(payload));
      break;
    case "project:deleted":
      expect(client.getQueryState(key.project())).toBeUndefined();
      break;
  }
  const first = snapshot();
  applyRealtimeEvent(client, ws, incoming);
  expect(snapshot()).toEqual(first);
});

test("comment upserts sort by the full instant then ID, preserve truncation, and ignore an uncached thread", () => {
  seed();
  const timestamp = "2026-11-26T17:00:00.000002-08:00";
  const older = { ...comment, id: "z", created_at: "2026-11-27T01:00:00.000001Z" };
  for (const payload of [{ ...comment, issue_id: "missing-thread" }, { ...comment, id: "a", created_at: timestamp },
    { ...comment, id: "b", created_at: timestamp }, older]) {
    applyRealtimeEvent(client, ws, event("comment:created", payload));
  }
  expect(client.getQueryData<CommentList>(key.thread())).toMatchObject({
    comments: [{ id: "comment" }, { id: "z" }, { id: "a" }, { id: "b" }], truncated: true,
  });
  expect(client.getQueryState(workKeys.comments(ws, "missing-thread"))).toBeUndefined();
});

test.each([
  ["issue:created", [...lists, key.detail, key.alias, key.unrelatedDetail, key.parent, key.parentAlias, key.children, key.projects, key.project, key.otherProject, key.pins]],
  ["issue:updated", [...lists, key.detail, key.alias, key.unrelatedDetail, key.parent, key.parentAlias, key.children, key.projects, key.project, key.otherProject, key.pins]],
  ["issue:deleted", [...lists, key.detail, key.alias, key.unrelatedDetail, key.parent, key.parentAlias, key.children, key.projects, key.project, key.otherProject, key.pins]],
  ["comment:created", [key.thread, key.otherThread]],
  ["comment:updated", [key.thread, key.otherThread]],
  ["comment:deleted", [key.thread, key.otherThread]],
  ["activity:created", [key.activities]],
  ["issue_attachments:changed", [key.detail, key.alias, key.unrelatedDetail, key.parent, key.parentAlias, key.thread, key.otherThread, key.attachments]],
  ["project:created", [key.projects, key.project, key.otherProject]],
  ["project:updated", [key.projects, key.project, key.otherProject, key.pins]],
  ["project:deleted", [key.projects, key.project, key.otherProject, ...lists, key.pins]],
  ["project_resource:changed", [key.resources]],
  ["issue_positions:changed", lists],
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

test("issue and position events defer list invalidations until the last pending move and refetch once", async () => {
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
  applyRealtimeEvent(client, ws, event("issue:updated", issue));
  applyRealtimeEvent(client, ws, event("issue_positions:changed", { status_key: "todo" }));
  expect(client.getQueryState(options.queryKey)?.isInvalidated).toBe(false);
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

test.each(["comment:created", "comment:updated"])("%s survives an older in-flight thread read", async type => {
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
    expect(observer.getCurrentResult().data?.comments).toContainEqual(CommentSchema.parse(incoming));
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

test("comment upserts preserve a higher revision and break parsed-time ties by id", () => {
  seed();
  for (const payload of [
    { ...comment, revision: 2, body: "Newest" },
    { ...comment, revision: 1, body: "Old" },
    { ...comment, id: "B", created_at: "2026-11-26T17:00:00.000-08:00" },
    { ...comment, id: "a" },
  ]) {
    applyRealtimeEvent(client, ws, event("comment:updated", payload));
  }
  expect(client.getQueryData<CommentList>(key.thread())?.comments).toMatchObject([
    { id: "B" }, { id: "a" }, { id: comment.id, revision: 2, body: "Newest" },
  ]);
});

test.each([
  ["issue:created", { ...issue, parent_id: null }, key.children],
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
    await vi.waitFor(() => expect(observer.getCurrentResult().data).toBe("fresh"));
    expect(queryFn).toHaveBeenCalledOnce();
  } finally {
    stop();
  }
});
