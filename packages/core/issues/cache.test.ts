// @vitest-environment node
import { InfiniteQueryObserver, MutationObserver, QueryClient, QueryObserver, type InfiniteData } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, expectTypeOf, test, vi } from "vitest";
import {
  ApiError, boardColumnQueryOptions, createApiClient, IssueDetailSchema, IssueSchema, issuesQueryOptions, slotNeighbours, workKeys,
  useCreateIssueMutation, useDeleteIssueMutation, useMoveIssueMutation, useUpdateIssueMutation,
  type ApiClient, type Issue, type IssueList, type MovedIssue,
} from "../index";

let client: QueryClient;
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => {
    const observer = new MutationObserver(client, options);
    return { mutateAsync: observer.mutate };
  },
}));

const ws = "workspace";
const time = "2026-11-27T01:23:45Z";
function row(id: string, status = "todo", number = 12) {
  return {
    id, number, identifier: `ACM-${number}`, title: id, description: "", status_key: status, priority: "none",
    assignee: null, creator: { type: "member", id: "user" }, project_id: "project", parent_id: "parent",
    start_date: null, due_date: null, position: 0, revision: 1, created_at: time, updated_at: time,
    sub_issue_count: 0, sub_issue_done_count: 0,
  };
}
const card = IssueSchema.parse(row("card"));
const first = IssueSchema.parse(row("first", "review", 13));
const second = IssueSchema.parse(row("second", "review", 14));
const parent = IssueSchema.parse(row("parent", "todo", 2));
const alternateParent = IssueSchema.parse(row("new-parent", "todo", 3));
const source = workKey("todo");
const destination = workKey("review");
const unrelated = workKey("done");
function workKey(statusKey: string) {
  return () => workKeys.issues(ws, { statusKey, sort: "position" });
}
function pages(...issues: Issue[][]): InfiniteData<IssueList, string | null> {
  return {
    pages: issues.map((items, index) => ({ issues: items, nextCursor: index + 1 < issues.length ? "next" : null })),
    pageParams: issues.map((_, index) => index ? "next" : null),
  };
}
function ids(key: ReturnType<ReturnType<typeof workKey>>) {
  return client.getQueryData<InfiniteData<IssueList>>(key)?.pages.map(page => page.issues.map(issue => issue.id));
}
function apiWithFetch() {
  const fetch = vi.fn<typeof globalThis.fetch>();
  return { api: createApiClient({ baseUrl: "https://baton.test", fetch }), fetch };
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});

test("work keys are scoped and the builders forward the opaque cursor", async () => {
  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(Response.json({ issues: [row("first", "review")], next_cursor: "next+/=" }))
    .mockResolvedValueOnce(Response.json({ issues: [row("second", "review")], next_cursor: null }));
  const list = issuesQueryOptions(api, ws, { statusKey: ["todo", "review"], sort: "number", limit: 1 });
  const board = boardColumnQueryOptions(api, ws, "review", { projectId: "project", limit: 1 });

  expect(list.queryKey).toEqual(["ws", ws, "issues", { statusKey: ["review", "todo"], sort: "number", limit: 1 }]);
  expect(board.queryKey).toEqual(["ws", ws, "issues", { projectId: "project", limit: 1, statusKey: ["review"] }]);
  const data = await client.fetchInfiniteQuery({ ...board, pages: 3 });
  expect(data.pageParams).toEqual([null, "next+/="]);
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    "https://baton.test/api/issues?project_id=project&status_key=review&limit=1",
    "https://baton.test/api/issues?project_id=project&status_key=review&limit=1&cursor=next%2B%2F%3D",
  ]);
  expect(workKeys.statuses(ws)).toEqual(["ws", ws, "statuses"]);
  expect(workKeys.workflows(ws)).toEqual(["ws", ws, "workflows"]);
  expect(workKeys.workflow(ws, "wf")).toEqual(["ws", ws, "workflow", "wf"]);
  expect(workKeys.projects(ws)).toEqual(["ws", ws, "projects"]);
  expect(workKeys.project(ws, "p")).toEqual(["ws", ws, "project", "p"]);
  expect(workKeys.projectResources(ws, "p")).toEqual(["ws", ws, "project-resources", "p"]);
  expect(workKeys.issue(ws, "ACM-12")).toEqual(["ws", ws, "issue", "ACM-12"]);
  expect(workKeys.issueChildren(ws, "card")).toEqual(["ws", ws, "issue-children", "card"]);
});

test("agent filters serialize and match both actor type and ID in optimistic board moves", async () => {
  const { api, fetch } = apiWithFetch();
  const agentOnly = workKeys.issues(ws, { statusKey: "review", assignee: "agent:same" });
  const memberOnly = workKeys.issues(ws, { statusKey: "review", assignee: "member:same" });
  const unassigned = workKeys.issues(ws, { statusKey: "review", assignee: "none" });
  const wrongAgent = workKeys.issues(ws, { statusKey: "review", assignee: "agent:other" });
  const agent = { ...card, assignee: { type: "agent", id: "same" } } satisfies Issue;
  const member = { ...first, assignee: { type: "member", id: "same" } } satisfies Issue;
  client.setQueryData(workKeys.issues(ws, { statusKey: "todo" }), pages([agent]));
  client.setQueryData(memberOnly, pages([member]));
  client.setQueryData(unassigned, pages([second]));
  client.setQueryData(wrongAgent, pages([]));
  fetch.mockResolvedValueOnce(Response.json({ issues: [], next_cursor: null }));
  await client.fetchInfiniteQuery(boardColumnQueryOptions(api, ws, "review", { assignee: "agent:same" }));
  expect(new URL(String(fetch.mock.calls[0]?.[0])).searchParams.get("assignee")).toBe("agent:same");

  fetch.mockImplementationOnce(async () => {
    expect(ids(agentOnly)).toEqual([["card"]]);
    expect(ids(memberOnly)).toEqual([["first"]]);
    expect(ids(unassigned)).toEqual([["second"]]);
    expect(ids(wrongAgent)).toEqual([[]]);
    return Response.json({ ...row("card", "review"), assignee: agent.assignee, rebalanced: false });
  });
  await useMoveIssueMutation(api, ws).mutateAsync({ id: agent.id, input: { statusKey: "review", beforeId: null, afterId: null } });
  expect(ids(agentOnly)).toEqual([["card"]]);
});

test("cross-column move is immediate across loaded pages and rolls back on 409", async () => {
  const { api, fetch } = apiWithFetch();
  client.setQueryData(source(), pages([card]));
  client.setQueryData(destination(), pages([first], [second]));
  client.setQueryData(unrelated(), pages([]));
  client.setQueryData(workKeys.issue(ws, card.identifier), card);
  const otherWs = workKeys.issues("other", { statusKey: "todo", sort: "position" });
  client.setQueryData(otherWs, pages([card]));

  fetch.mockImplementationOnce(async () => {
    expect(ids(source())).toEqual([[]]);
    expect(ids(destination())).toEqual([["first", "card"], ["second"]]);
    expect(ids(otherWs)).toEqual([["card"]]);
    return Response.json({ error: { code: "stale_neighbours", message: "Moved" } }, { status: 409 });
  });
  const mutation = useMoveIssueMutation(api, ws);
  const error = await mutation.mutateAsync({
    id: card.identifier, input: { statusKey: "review", beforeId: "first", afterId: "second" },
  }).catch((reason: unknown) => reason);
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ status: 409, code: "stale_neighbours" });
  expect(client.getQueryData(source())).toEqual(pages([card]));
  expect(client.getQueryData(destination())).toEqual(pages([first], [second]));
  expect(client.getQueryData(workKeys.issue(ws, card.identifier))).toEqual(card);
  expect(client.getQueryState(unrelated())?.isInvalidated).toBe(false);
});

test.each([false, true])("same-column move writes the server issue and considers rebalance=%s", async rebalanced => {
  const { api, fetch } = apiWithFetch();
  const moving = { ...card, statusKey: "review" };
  const attachment = {
    id: "file", filename: "notes.txt", content_type: "text/plain", size: 5, url: "/file", created_at: time,
  };
  client.setQueryData(workKeys.issue(ws, card.identifier), IssueDetailSchema.parse({ ...row("card"), attachments: [attachment] }));
  client.setQueryData(destination(), pages([first, second, moving]));
  client.setQueryData(unrelated(), pages([]));
  const list = workKeys.issues(ws, { sort: "updated" });
  client.setQueryData(list, pages([moving]));
  const memberOnly = workKeys.issues(ws, { statusKey: "review", sort: "position", assignee: "member:next" });
  client.setQueryData(memberOnly, pages([]));
  const response = { ...row("card", "review"), position: -40, assignee: { type: "member", id: "next" }, rebalanced };
  fetch.mockImplementationOnce(async () => {
    expect(ids(destination())).toEqual([["card", "first", "second"]]);
    return Response.json(response);
  });
  const mutation = useMoveIssueMutation(api, ws);
  expectTypeOf<typeof mutation.data>().toEqualTypeOf<MovedIssue | undefined>();
  await mutation.mutateAsync({ id: card.id, input: { statusKey: "review", beforeId: null, afterId: null } });
  const cached = { ...IssueSchema.parse(response), position: rebalanced ? moving.position : response.position };
  expect(client.getQueryData(destination())).toEqual(pages([cached, first, second]));
  expect(client.getQueryData(memberOnly)).toEqual(pages([cached]));
  expect(client.getQueryData(workKeys.issue(ws, card.identifier))).toEqual(IssueDetailSchema.parse({ ...response, attachments: [attachment] }));
  expect(client.getQueryData(workKeys.issue(ws, card.id))).toEqual(IssueDetailSchema.parse({ ...response, attachments: [attachment] }));
  expect(client.getQueryState(destination())?.isInvalidated).toBe(rebalanced);
  expect(client.getQueryState(unrelated())?.isInvalidated).toBe(false);
  expect(client.getQueryState(list)?.isInvalidated).toBe(true);
});

test("move refreshes an affected filtered board when the drop anchors are absent", async () => {
  const { api, fetch } = apiWithFetch();
  const filtered = workKeys.issues(ws, { statusKey: "review", sort: "position", projectId: "project" });
  client.setQueryData(source(), pages([card]));
  client.setQueryData(filtered, pages([]));
  fetch.mockResolvedValueOnce(Response.json({ ...row("card", "review"), rebalanced: false }));
  await useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: "unloaded", afterId: null },
  });
  expect(client.getQueryState(filtered)?.isInvalidated).toBe(true);
  expect(ids(filtered)).toEqual([[]]);
});

test.each(["create", "update", "delete"] as const)("%s refreshes affected lists, project progress and parent caches", async operation => {
  const { api, fetch } = apiWithFetch();
  const parentList = workKeys.issueChildren(ws, "parent");
  const nextParentList = workKeys.issueChildren(ws, "new-parent");
  const project = workKeys.project(ws, "project");
  const nextProject = workKeys.project(ws, "new-project");
  const otherProject = workKeys.project(ws, "unrelated");
  for (const key of [parentList, nextParentList, project, nextProject, otherProject, workKeys.projects(ws)]) {
    client.setQueryData(key, { issues: [] });
  }
  client.setQueryData(source(), pages(operation === "create" ? [] : [card]));
  client.setQueryData(unrelated(), pages([]));
  client.setQueryData(workKeys.issue(ws, parent.id), parent);
  client.setQueryData(workKeys.issue(ws, alternateParent.identifier), alternateParent);
  if (operation === "create") {
    fetch.mockResolvedValueOnce(Response.json(row("card")));
    await useCreateIssueMutation(api, ws).mutateAsync({ title: "Card" });
  } else if (operation === "update") {
    fetch.mockResolvedValueOnce(Response.json({ ...row("card"), parent_id: "new-parent", project_id: "new-project" }));
    await useUpdateIssueMutation(api, ws).mutateAsync({ id: card.identifier, input: { parentId: "new-parent", projectId: "new-project" } });
  } else {
    fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await useDeleteIssueMutation(api, ws).mutateAsync(card.identifier);
  }
  for (const key of [source(), parentList, workKeys.issue(ws, parent.id), project, workKeys.projects(ws)]) {
    expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  }
  for (const key of [nextParentList, nextProject, workKeys.issue(ws, alternateParent.identifier)]) {
    expect(client.getQueryState(key)?.isInvalidated).toBe(operation === "update");
  }
  expect(client.getQueryState(otherProject)?.isInvalidated).toBe(false);
  expect(client.getQueryState(unrelated())?.isInvalidated).toBe(false);
  expect(client.getQueryData(workKeys.issue(ws, card.identifier))).toEqual(
    operation === "delete" ? undefined : { ...card, attachments: [], reactions: [], duplicates: [], doneChecks: [], ...(operation === "update" && { parentId: "new-parent", projectId: "new-project" }) },
  );
  if (operation === "delete") expect(ids(source())).toEqual([[]]);
});

test("equivalent issue-list filters share one key and one request", async () => {
  const { api, fetch } = apiWithFetch();
  fetch.mockImplementation(async () => Response.json({ issues: [], next_cursor: null }));
  const aliases = [
    issuesQueryOptions(api, ws, { statusKey: "todo" }),
    issuesQueryOptions(api, ws, { statusKey: ["todo"] }),
    issuesQueryOptions(api, ws, { statusKey: ["todo", "todo"], sort: "position", limit: 50, q: undefined }),
    boardColumnQueryOptions(api, ws, "todo"),
  ];
  for (const options of aliases) {
    expect(options.queryKey).toStrictEqual(["ws", ws, "issues", { statusKey: ["todo"] }]);
    await client.fetchInfiniteQuery(options);
  }
  expect(fetch).toHaveBeenCalledExactlyOnceWith("https://baton.test/api/issues?status_key=todo", expect.anything());
  expect(client.getQueryCache().getAll()).toHaveLength(1);
  expect(workKeys.issues(ws, { statusKey: ["todo", "done", "todo"] }))
    .toEqual(workKeys.issues(ws, { statusKey: ["done", "todo"] }));
});

test.each(["update", "delete"] as const)("%s without a cached baseline changes only the expected keys", async operation => {
  const { api, fetch } = apiWithFetch();
  const detail = workKeys.issue(ws, card.identifier);
  const detailById = workKeys.issue(ws, card.id);
  const relatedProject = workKeys.project(ws, "project");
  const otherProject = workKeys.project(ws, "other");
  const projects = workKeys.projects(ws);
  const relatedChildren = workKeys.issueChildren(ws, "parent");
  const otherChildren = workKeys.issueChildren(ws, "other-parent");
  const deletedChildren = workKeys.issueChildren(ws, card.id);
  const parentDetail = workKeys.issue(ws, parent.id);
  const parentAlias = workKeys.issue(ws, parent.identifier);
  const observer = new QueryObserver(client, { queryKey: detail, enabled: false });
  unsubscribe.push(observer.subscribe(() => {}));
  client.setQueryData(source(), pages([]));
  client.setQueryData(unrelated(), pages([]));
  for (const key of [relatedProject, otherProject, projects, relatedChildren, otherChildren, deletedChildren,
    workKeys.projectResources(ws, "project"),
    workKeys.issueChildren("other", "parent"), workKeys.projects("other"), workKeys.project("other", "project")]) {
    client.setQueryData(key, { issues: [] });
  }
  client.setQueryData(parentDetail, parent);
  client.setQueryData(parentAlias, parent);
  client.setQueryData(workKeys.issues("other", {}), pages([]));
  const before = new Set(client.getQueryCache().getAll().map(query => query.queryHash));
  const removed = vi.fn();
  unsubscribe.push(client.getQueryCache().subscribe(event => {
    if (event.type === "removed") removed(event.query.queryKey);
  }));
  if (operation === "update") {
    fetch.mockResolvedValueOnce(Response.json(row("card")));
    await useUpdateIssueMutation(api, ws).mutateAsync({ id: card.identifier, input: { priority: "high" } });
    expect(client.getQueryData(detail)).toEqual({ ...card, attachments: [], reactions: [], duplicates: [], doneChecks: [] });
    expect(client.getQueryData(detailById)).toEqual({ ...card, attachments: [], reactions: [], duplicates: [], doneChecks: [] });
  } else {
    const resolveDelete = deferResponse(fetch);
    const deletion = useDeleteIssueMutation(api, ws).mutateAsync(card.identifier);
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
    // A detail fetch can supply the aliases after the delete has already started.
    client.setQueryData(detailById, card);
    resolveDelete(new Response(null, { status: 204 }));
    await deletion;
    expect(client.getQueryState(detail)?.isInvalidated).toBe(true);
    expect(client.getQueryState(detailById)).toBeUndefined();
  }

  const queries = client.getQueryCache().getAll();
  const invalidated = queries.filter(query => query.state.isInvalidated).map(query => query.queryKey);
  expect(new Set(invalidated)).toEqual(new Set([
    source(), unrelated(), relatedProject, relatedChildren, projects,
    ...(operation === "update" ? [detail, parentDetail, parentAlias] : [detail, otherProject, otherChildren, deletedChildren]),
  ]));
  expect(new Set(removed.mock.calls.map(([key]) => key)))
    .toEqual(new Set(operation === "update" ? [] : [detailById]));
  expect(queries.filter(query => !before.has(query.queryHash)).map(query => query.queryKey))
    .toEqual(operation === "update" ? [detailById] : []);
  expect(fetch).toHaveBeenCalledTimes(1);
});

test.each(["unknown", "learned during delete"] as const)(
  "delete preserves a disabled observer and removes unobserved aliases (%s)",
  async alias => {
    const { api, fetch } = apiWithFetch();
    const detail = workKeys.issue(ws, card.id);
    const observer = new QueryObserver(client, { queryKey: detail, enabled: false });
    unsubscribe.push(observer.subscribe(() => {}));
    const resolveDelete = deferResponse(fetch);
    const deletion = useDeleteIssueMutation(api, ws).mutateAsync(card.id);
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
    if (alias === "learned during delete") client.setQueryData(workKeys.issue(ws, card.identifier), card);
    resolveDelete(new Response(null, { status: 204 }));
    await deletion;
    expect(client.getQueryCache().getAll().map(query => query.queryKey)).toEqual([detail]);
    expect(client.getQueryState(detail)?.isInvalidated).toBe(true);
  },
);

test("delete cancels a pending issue detail refresh when only a disabled observer remains", async () => {
  const { api, fetch } = apiWithFetch();
  const queryKey = workKeys.issue(ws, card.id);
  const detail = IssueDetailSchema.parse(row("card"));
  let refreshSignal: AbortSignal | undefined;
  const observer = new QueryObserver(client, {
    queryKey, initialData: detail, enabled: false,
    queryFn: ({ signal }) => {
      refreshSignal ??= signal;
      return api.getIssue(card.id);
    },
  });
  unsubscribe.push(observer.subscribe(() => {}));
  const resolveRefresh = deferResponse(fetch);
  fetch.mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockImplementation(async () => Response.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 }));

  const refresh = observer.refetch();
  expect(refreshSignal?.aborted).toBe(false);
  await useDeleteIssueMutation(api, ws).mutateAsync(card.id);

  expect(fetch).toHaveBeenCalledTimes(2);
  expect(refreshSignal?.aborted).toBe(true);
  expect(client.getQueryState(queryKey)).toMatchObject({ isInvalidated: true, fetchStatus: "idle", data: detail });
  resolveRefresh(Response.json(row("card")));
  await refresh;
});

test.each(["update", "delete"] as const)("%s without any cached queries completes", async operation => {
  const { api, fetch } = apiWithFetch();
  expect(client.getQueryCache().getAll()).toEqual([]);
  if (operation === "update") {
    fetch.mockResolvedValueOnce(Response.json(row("card")));
    await useUpdateIssueMutation(api, ws).mutateAsync({ id: card.identifier, input: { priority: "high" } });
    expect(client.getQueryState(workKeys.issue(ws, card.identifier))?.isInvalidated).toBe(true);
  } else {
    fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await useDeleteIssueMutation(api, ws).mutateAsync(card.identifier);
    expect(client.getQueryCache().getAll()).toEqual([]);
  }
  expect(fetch).toHaveBeenCalledTimes(1);
});

test.each([false, true])("successful cross-column move refreshes the source only when its cursor moved (%s)", async hasCursor => {
  const { api, fetch } = apiWithFetch();
  client.setQueryData(source(), hasCursor ? pages([card], []) : pages([card]));
  client.setQueryData(destination(), pages([first]));
  const excluded = workKeys.issues(ws, { statusKey: "review", sort: "position", projectId: "other" });
  client.setQueryData(excluded, pages([]));
  fetch.mockResolvedValueOnce(Response.json({ ...row("card", "review"), rebalanced: false }));
  await useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: null, afterId: null },
  });
  expect(ids(source())).toEqual(hasCursor ? [[], []] : [[]]);
  expect(ids(destination())).toEqual([["card", "first"]]);
  expect(client.getQueryState(source())?.isInvalidated).toBe(hasCursor);
  expect(client.getQueryState(destination())?.isInvalidated).toBe(false);
  expect(client.getQueryState(excluded)?.isInvalidated).toBe(false);
});

const unsubscribe: (() => void)[] = [];
afterEach(() => {
  unsubscribe.splice(0).forEach(stop => stop());
  client.clear();
});

function observeColumn(api: ApiClient, status: string, data: ReturnType<typeof pages>) {
  const options = boardColumnQueryOptions(api, ws, status);
  client.setQueryData(options.queryKey, data);
  const observer = new InfiniteQueryObserver(client, options);
  unsubscribe.push(observer.subscribe(() => {}));
  return {
    key: options.queryKey,
    state: () => observer.getCurrentResult(),
    cards: () => observer.getCurrentResult().data?.pages.flatMap(page => page.issues) ?? [],
    refetch: () => observer.refetch(),
  };
}

function deferResponse(fetch: ReturnType<typeof apiWithFetch>["fetch"]) {
  let resolve: (response: Response) => void = () => {};
  const promise = new Promise<Response>(finish => { resolve = finish; });
  fetch.mockReturnValueOnce(promise);
  return resolve;
}

function movedResponse(issue: Issue, status = issue.statusKey, rebalanced = false) {
  return Response.json({ ...row(issue.id, status, issue.number), position: 42, rebalanced });
}

function conflictResponse() {
  return Response.json({ error: { code: "stale_neighbours", message: "Moved" } }, { status: 409 });
}

function requestBodies(fetch: ReturnType<typeof apiWithFetch>["fetch"]) {
  return fetch.mock.calls.map(([url, options]) => [url, options?.body]);
}

test.each([false, true])("overlapping drags patch both cards before either response and send anchors in drag order (rebalance=%s)", async rebalanced => {
  const { api, fetch } = apiWithFetch();
  const moving = { ...card, statusKey: "review" };
  const column = observeColumn(api, "review", pages([moving, first, second]));
  const resolveFirst = deferResponse(fetch);
  const resolveSecond = deferResponse(fetch);
  const resolveRefetch = deferResponse(fetch);
  const drag = (issue: Issue, dropIndex: number) => useMoveIssueMutation(api, ws).mutateAsync({
    id: issue.id, input: { statusKey: "review", ...slotNeighbours(column.cards(), dropIndex, issue.id) },
  });
  const firstMove = drag(moving, 2);
  await Promise.resolve();
  expect(column.cards().map(issue => issue.id)).toEqual(["first", "second", "card"]);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));

  const secondMove = drag(first, 2);
  await Promise.resolve();
  expect(column.cards().map(issue => issue.id)).toEqual(["second", "card", "first"]);
  expect(requestBodies(fetch)).toEqual([
    ["https://baton.test/api/issues/card/move", JSON.stringify({ status_key: "review", before_id: "second", after_id: null })],
  ]);

  resolveFirst(movedResponse(moving, "review", rebalanced));
  await firstMove;
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(column.cards().map(issue => [issue.id, issue.position])).toEqual([["second", 0], ["card", 0], ["first", 0]]);
  expect(requestBodies(fetch)[1]).toEqual([
    "https://baton.test/api/issues/first/move", JSON.stringify({ status_key: "review", before_id: "card", after_id: null }),
  ]);
  resolveSecond(movedResponse(first));
  await secondMove;
  expect(column.state().isFetching).toBe(true);
  expect(fetch).toHaveBeenCalledTimes(3);
  resolveRefetch(Response.json({ issues: [row("second", "review", 14), row("card", "review"), row("first", "review", 13)], next_cursor: null }));
  await vi.waitFor(() => expect(column.state().isFetching).toBe(false));
  expect(column.cards().map(issue => issue.id)).toEqual(["second", "card", "first"]);
});

test("a failed first drag leaves the second in place until the final refetch reconciles both", async () => {
  const { api, fetch } = apiWithFetch();
  const moving = { ...card, statusKey: "review" };
  const column = observeColumn(api, "review", pages([moving, first, second]));
  const resolveFirst = deferResponse(fetch);
  const resolveSecond = deferResponse(fetch);
  const resolveRefetch = deferResponse(fetch);
  const firstMove = useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: second.id, afterId: null },
  }).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  const secondMove = useMoveIssueMutation(api, ws).mutateAsync({
    id: first.id, input: { statusKey: "review", beforeId: null, afterId: second.id },
  });
  await Promise.resolve();
  expect(column.cards().map(issue => issue.id)).toEqual(["first", "second", "card"]);

  resolveFirst(conflictResponse());
  const error = await firstMove;
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ code: "stale_neighbours" });
  expect(column.cards().map(issue => issue.id)).toEqual(["first", "second", "card"]);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  resolveSecond(movedResponse(first));
  await secondMove;
  expect(fetch).toHaveBeenCalledTimes(3);
  resolveRefetch(Response.json({ issues: [row("card", "review"), row("first", "review", 13), row("second", "review", 14)], next_cursor: null }));
  await vi.waitFor(() => expect(column.cards().map(issue => issue.id)).toEqual(["card", "first", "second"]));
});

test.each(["conflict", "rebalance"] as const)("a third drag reissues the reconciliation fetch after %s", async outcome => {
  const { api, fetch } = apiWithFetch();
  const moving = { ...card, statusKey: "review" };
  const column = observeColumn(api, "review", pages([moving, first, second]));
  const resolveA = deferResponse(fetch);
  const resolveB = deferResponse(fetch);
  const resolveCancelled = deferResponse(fetch);
  const resolveC = deferResponse(fetch);
  const resolveReconciliation = deferResponse(fetch);
  const drag = (issue: Issue, dropIndex: number) => useMoveIssueMutation(api, ws).mutateAsync({
    id: issue.id, input: { statusKey: "review", ...slotNeighbours(column.cards(), dropIndex, issue.id) },
  });
  const moveA = drag(moving, 2).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  const moveB = drag(first, 1);
  expect(column.cards().map(issue => issue.id)).toEqual(["second", "first", "card"]);

  resolveA(outcome === "conflict" ? conflictResponse() : movedResponse(moving, "review", true));
  const resultA = await moveA;
  if (outcome === "conflict") expect(resultA).toMatchObject({ code: "stale_neighbours" });
  else expect(resultA).toMatchObject({ rebalanced: true });
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  resolveB(movedResponse(first));
  await moveB;
  expect(fetch).toHaveBeenCalledTimes(3);
  expect(column.state().isFetching).toBe(true);
  expect(column.state().isStale).toBe(true);

  const moveC = drag(second, 0);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(4));
  expect(column.cards().map(issue => issue.id)).toEqual(["second", "first", "card"]);
  expect(column.state().isFetching).toBe(false);
  resolveC(movedResponse(second));
  await moveC;
  expect(fetch.mock.calls.map(([url, options]) => [options?.method ?? "GET", new URL(String(url)).pathname])).toEqual([
    ["POST", "/api/issues/card/move"],
    ["POST", "/api/issues/first/move"],
    ["GET", "/api/issues"],
    ["POST", "/api/issues/second/move"],
    ["GET", "/api/issues"],
  ]);

  const firstRow = row("first", "review", 13);
  const movedRow = row("card", "review");
  const serverOrder = [row("second", "review", 14),
    ...(outcome === "conflict" ? [movedRow, firstRow] : [firstRow, movedRow]),
  ].map((issue, index) => ({ ...issue, position: (index + 1) * 100 }));
  resolveCancelled(Response.json({ issues: [], next_cursor: null }));
  resolveReconciliation(Response.json({ issues: serverOrder, next_cursor: null }));
  await vi.waitFor(() => expect(column.cards()).toEqual(serverOrder.map(issue => IssueSchema.parse(issue))));
  expect(column.state().isFetching).toBe(false);
});

test("a lone stale_neighbours error restores both columns and refetches each once", async () => {
  const { api, fetch } = apiWithFetch();
  const from = observeColumn(api, "todo", pages([card]));
  const to = observeColumn(api, "review", pages([first, second]));
  const resolveMove = deferResponse(fetch);
  const move = useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: first.id, afterId: second.id },
  }).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  expect(from.cards()).toEqual([]);
  expect(to.cards().map(issue => issue.id)).toEqual(["first", "card", "second"]);

  // Hold the column responses to observe the rollback before reconciliation lands.
  const resolveColumns = [deferResponse(fetch), deferResponse(fetch)];
  resolveMove(conflictResponse());
  const error = await move;
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ status: 409, code: "stale_neighbours" });
  expect(from.state().data).toEqual(pages([card]));
  expect(to.state().data).toEqual(pages([first, second]));
  const getUrls = fetch.mock.calls.slice(1).map(([url]) => String(url));
  expect(getUrls).toHaveLength(2);
  expect(new Set(getUrls)).toEqual(new Set([
    "https://baton.test/api/issues?status_key=todo",
    "https://baton.test/api/issues?status_key=review",
  ]));
  resolveColumns.forEach((resolve, index) => resolve(Response.json({
    issues: getUrls[index]?.endsWith("=todo") ? [row("card")] : [row("second", "review", 14), row("first", "review", 13)],
    next_cursor: null,
  })));
  await vi.waitFor(() => expect(to.cards()).toEqual([second, first]));
  expect(from.cards()).toEqual([card]);
});

test("a failed drag of an uncached card refreshes the target column", async () => {
  const { api, fetch } = apiWithFetch();
  const from = observeColumn(api, "todo", pages([]));
  const to = observeColumn(api, "review", pages([first]));
  const resolveMove = deferResponse(fetch);
  const resolveTarget = deferResponse(fetch);
  const move = useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: null, afterId: first.id },
  }).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  resolveMove(conflictResponse());
  expect(await move).toBeInstanceOf(ApiError);
  expect(fetch.mock.calls.slice(1).map(([url]) => url)).toEqual([
    "https://baton.test/api/issues?status_key=review",
  ]);
  expect(from.state().isStale).toBe(false);
  resolveTarget(Response.json({ issues: [row("first", "review", 13)], next_cursor: null }));
  await vi.waitFor(() => expect(to.state().isFetching).toBe(false));
});

test("failed drag preserves a newer column refetch and invalidates that column", async () => {
  const { api, fetch } = apiWithFetch();
  const column = observeColumn(api, "review", pages([first, second]));
  const resolveMove = deferResponse(fetch);
  const resolveNewer = deferResponse(fetch);
  const resolveReconciliation = deferResponse(fetch);
  const move = useMoveIssueMutation(api, ws).mutateAsync({
    id: second.id, input: { statusKey: "review", beforeId: null, afterId: first.id },
  }).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  expect(column.cards()).toEqual([second, first]);
  const refetch = column.refetch();
  const newerRows = [row("first", "review", 13), row("new-card", "review", 15), row("second", "review", 14)];
  resolveNewer(Response.json({ issues: newerRows, next_cursor: null }));
  const { data: newer } = await refetch;

  resolveMove(conflictResponse());
  expect(await move).toBeInstanceOf(ApiError);
  expect(column.state().data).toBe(newer);
  expect(client.getQueryState(column.key)?.isInvalidated).toBe(true);
  expect(fetch).toHaveBeenCalledTimes(3);
  resolveReconciliation(Response.json({ issues: newerRows, next_cursor: null }));
  await vi.waitFor(() => expect(column.state().isFetching).toBe(false));
  expect(column.state().data).toBe(newer);
});

test("clearing the mutation cache lets the next drag drain the cancelled column fetches", async () => {
  const { api, fetch } = apiWithFetch();
  const from = observeColumn(api, "todo", pages([card]));
  const to = observeColumn(api, "review", pages([first, second]));
  const resolveFrom = deferResponse(fetch);
  const resolveTo = deferResponse(fetch);
  const resolveAbandoned = deferResponse(fetch);
  const [oldFrom, oldTo] = [from.refetch(), to.refetch()];
  const abandoned = useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: null, afterId: first.id },
  });
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
  expect(client.isMutating()).toBe(1);
  client.getMutationCache().clear();
  expect(client.isMutating()).toBe(0);

  const resolveMove = deferResponse(fetch);
  const move = useMoveIssueMutation(api, ws).mutateAsync({
    id: second.id, input: { statusKey: "review", beforeId: null, afterId: card.id },
  });
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(4));
  const resolveColumns = [deferResponse(fetch), deferResponse(fetch)];
  resolveMove(movedResponse(second));
  await move;

  const getUrls = fetch.mock.calls.slice(4).map(([url]) => String(url));
  expect(getUrls).toHaveLength(2);
  expect(new Set(getUrls)).toEqual(new Set([
    "https://baton.test/api/issues?status_key=todo",
    "https://baton.test/api/issues?status_key=review",
  ]));
  const reviewRows = [row("second", "review", 14), row("card", "review"), row("first", "review", 13)];
  resolveColumns.forEach((resolve, index) => resolve(Response.json({
    issues: getUrls[index]?.endsWith("=todo") ? [] : reviewRows,
    next_cursor: null,
  })));
  resolveFrom(Response.json({ issues: [], next_cursor: null }));
  resolveTo(Response.json({ issues: [], next_cursor: null }));
  await Promise.all([oldFrom, oldTo]);
  await vi.waitFor(() => expect(to.cards()).toEqual(reviewRows.map(issue => IssueSchema.parse(issue))));
  resolveAbandoned(movedResponse(card, "review"));
  await abandoned;
  expect(to.cards()).toEqual(reviewRows.map(issue => IssueSchema.parse(issue)));
  expect(fetch).toHaveBeenCalledTimes(6);
});

test("moving the same card twice retains the second slot during both responses", async () => {
  const { api, fetch } = apiWithFetch();
  const moving = { ...card, statusKey: "review" };
  const column = observeColumn(api, "review", pages([moving, first, second]));
  const resolveFirst = deferResponse(fetch);
  const resolveSecond = deferResponse(fetch);
  const resolveRefetch = deferResponse(fetch);
  const mutation = useMoveIssueMutation(api, ws);
  const firstMove = mutation.mutateAsync({ id: card.id, input: { statusKey: "review", beforeId: second.id, afterId: null } });
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  const secondMove = mutation.mutateAsync({ id: card.id, input: { statusKey: "review", beforeId: first.id, afterId: second.id } });
  await Promise.resolve();
  expect(column.cards().map(issue => issue.id)).toEqual(["first", "card", "second"]);
  resolveFirst(movedResponse(moving));
  await firstMove;
  expect(column.cards().map(issue => issue.id)).toEqual(["first", "card", "second"]);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  resolveSecond(movedResponse(moving));
  await secondMove;
  expect(column.cards().map(issue => issue.id)).toEqual(["first", "card", "second"]);
  resolveRefetch(Response.json({ issues: [row("first", "review", 13), row("card", "review"), row("second", "review", 14)], next_cursor: null }));
  await vi.waitFor(() => expect(column.state().isFetching).toBe(false));
  expect(column.cards().map(issue => issue.id)).toEqual(["first", "card", "second"]);
});

test("single failed drag restores the full snapshot and reissues the cancelled fetch without waiting", async () => {
  const { api, fetch } = apiWithFetch();
  const initial = pages([first, second]);
  const column = observeColumn(api, "review", initial);
  const resolveCancelled = deferResponse(fetch);
  const resolveMove = deferResponse(fetch);
  const resolveRefetch = deferResponse(fetch);
  const cancelled = column.refetch();
  const move = useMoveIssueMutation(api, ws).mutateAsync({
    id: second.id, input: { statusKey: "review", beforeId: null, afterId: first.id },
  }).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(column.cards().map(issue => issue.id)).toEqual(["second", "first"]);
  resolveMove(conflictResponse());
  expect(await move).toBeInstanceOf(ApiError);
  expect(column.state().data).toEqual(initial);
  expect(fetch).toHaveBeenCalledTimes(3);
  resolveCancelled(Response.json({ issues: [], next_cursor: null }));
  resolveRefetch(Response.json({ issues: [row("first", "review", 13), row("second", "review", 14)], next_cursor: null }));
  await cancelled;
  await vi.waitFor(() => expect(column.state().isFetching).toBe(false));
  expect(column.state().data).toEqual(initial);
});

test.each(["todo", "review"])("moving to %s refreshes counters once at the end of the batch only on a status change", async status => {
  const { api, fetch } = apiWithFetch();
  observeColumn(api, "todo", pages([card]));
  observeColumn(api, "review", pages([first]));
  const counters = [
    workKeys.project(ws, "project"), workKeys.issue(ws, "parent"), workKeys.issueChildren(ws, "parent"),
  ].map(queryKey => {
    const queryFn = vi.fn(async () => new Promise(() => {}));
    client.setQueryData(queryKey, {});
    const observer = new QueryObserver(client, { queryKey, queryFn });
    unsubscribe.push(observer.subscribe(() => {}));
    return queryFn;
  });
  const resolveFirst = deferResponse(fetch);
  const resolveSecond = deferResponse(fetch);
  const move = useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: status, beforeId: null, afterId: null },
  });
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  const secondMove = useMoveIssueMutation(api, ws).mutateAsync({
    id: first.id, input: { statusKey: status === "todo" ? "review" : "todo", beforeId: null, afterId: null },
  });
  fetch.mockImplementation(async () => Response.json({ issues: [], next_cursor: null }));
  await Promise.resolve();
  resolveFirst(movedResponse(card, status));
  await move;
  for (const queryFn of counters) expect(queryFn).not.toHaveBeenCalled();
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  resolveSecond(movedResponse(first, status === "todo" ? "review" : "todo"));
  await secondMove;
  for (const queryFn of counters) expect(queryFn).toHaveBeenCalledTimes(status === "todo" ? 0 : 1);
});

test("an uncached card sends its anchors and refreshes the target without patching columns", async () => {
  const { api, fetch } = apiWithFetch();
  const column = observeColumn(api, "review", pages([first]));
  const resolveMove = deferResponse(fetch);
  const resolveRefetch = deferResponse(fetch);
  const move = useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: first.id, afterId: null },
  });
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  expect(column.cards()).toEqual([first]);
  expect(requestBodies(fetch)[0]).toEqual([
    "https://baton.test/api/issues/card/move", JSON.stringify({ status_key: "review", before_id: "first", after_id: null }),
  ]);
  resolveMove(movedResponse(card, "review"));
  await move;
  expect(column.cards()).toEqual([first]);
  expect(fetch).toHaveBeenCalledTimes(2);
  resolveRefetch(Response.json({ issues: [row("first", "review", 13), row("card", "review")], next_cursor: null }));
  await vi.waitFor(() => expect(column.cards().map(issue => issue.id)).toEqual(["first", "card"]));
});

test("move refreshes the board page when the inserted card crosses its loaded cursor boundary", async () => {
  const { api, fetch } = apiWithFetch();
  client.setQueryData(source(), pages([card]));
  client.setQueryData(destination(), pages([first], [second]));
  fetch.mockResolvedValueOnce(Response.json({ ...row("card", "review"), rebalanced: false }));
  await useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: first.id, afterId: second.id },
  });
  expect(client.getQueryState(destination())?.isInvalidated).toBe(true);
});

test("cross-column move refreshes parent counters on an optimistically patched board", async () => {
  const { api, fetch } = apiWithFetch();
  client.setQueryData(source(), pages([card, parent]));
  client.setQueryData(unrelated(), pages([]));
  fetch.mockResolvedValueOnce(Response.json({ ...row("card", "done"), rebalanced: false }));
  await useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "done", beforeId: null, afterId: null },
  });
  expect(ids(source())).toEqual([["parent"]]);
  expect(client.getQueryState(source())?.isInvalidated).toBe(true);
});

test("a move with no cached detail does not cache a detail with unknown attachments", async () => {
  const { api, fetch } = apiWithFetch();
  client.setQueryData(source(), pages([card]));
  fetch.mockResolvedValueOnce(Response.json({ ...row("card", "review"), rebalanced: false }));
  await useMoveIssueMutation(api, ws).mutateAsync({ id: card.id, input: { statusKey: "review", beforeId: null, afterId: null } });
  expect(client.getQueryData(workKeys.issue(ws, card.id))).toBeUndefined();
  expect(client.getQueryData(workKeys.issue(ws, card.identifier))).toBeUndefined();
});

test("replacing description attachments refreshes only the owning issue attachment index", async () => {
  const { api, fetch } = apiWithFetch();
  const index = workKeys.issueAttachments(ws, card.id);
  const another = workKeys.issueAttachments(ws, "another");
  const thread = workKeys.comments(ws, card.id);
  for (const key of [index, another, thread]) client.setQueryData(key, {});
  fetch.mockResolvedValueOnce(Response.json({ ...row("card"), attachments: [], revision: 2 }));
  await useUpdateIssueMutation(api, ws).mutateAsync({
    id: card.identifier, input: { descriptionAttachmentIds: [], revision: 1 },
  });
  expect(client.getQueryState(index)?.isInvalidated).toBe(true);
  expect(client.getQueryState(another)?.isInvalidated).toBe(false);
  expect(client.getQueryState(thread)?.isInvalidated).toBe(false);
});

test("successful move patches matching details and invalidates both attachment snapshots", async () => {
  const { api, fetch } = apiWithFetch();
  const byId = workKeys.issue(ws, card.id);
  const alias = workKeys.issue(ws, card.identifier);
  const attachment = { id: "file", filename: "notes.txt", content_type: "text/plain", size: 5, url: "/file", created_at: time };
  client.setQueryData(byId, IssueDetailSchema.parse({ ...row("card"), attachments: [attachment] }));
  client.setQueryData(alias, IssueDetailSchema.parse(row("card")));
  await client.invalidateQueries({ queryKey: byId });
  fetch.mockResolvedValueOnce(movedResponse(card, "review"));
  await useMoveIssueMutation(api, ws).mutateAsync({ id: card.id, input: { statusKey: "review", beforeId: null, afterId: null } });
  expect(client.getQueryData(byId)).toMatchObject({ statusKey: "review", attachments: [{ id: "file" }] });
  expect(client.getQueryData(alias)).toMatchObject({ statusKey: "review", attachments: [] });
  expect(client.getQueryState(byId)?.isInvalidated).toBe(true);
  expect(client.getQueryState(alias)?.isInvalidated).toBe(true);
});

test("moving an issue with a different cached detail revision keeps the detail stale", async () => {
  const { api, fetch } = apiWithFetch();
  const byId = workKeys.issue(ws, card.id);
  const older = IssueDetailSchema.parse(row("card"));
  client.setQueryData(byId, older);
  fetch.mockResolvedValueOnce(Response.json({ ...row("card", "review"), revision: 2, rebalanced: false }));
  await useMoveIssueMutation(api, ws).mutateAsync({ id: card.id, input: { statusKey: "review", beforeId: null, afterId: null } });
  expect(client.getQueryData(byId)).toBe(older);
  expect(client.getQueryState(byId)?.isInvalidated).toBe(true);
});

test("label, typeKey and creator filters decide which cached lists an issue belongs to", async () => {
  const { matchesIssue, listFilters } = await import("./cache");
  const labelled = IssueSchema.parse({ ...row("labelled"), labels: [{ id: "bug", name: "Bug", color: "#ef4444" }] });
  const bugIssue = IssueSchema.parse({ ...row("bug-card"), issue_type_key: "bug", custom_fields: { severity: "sev1" }, owner_id: "user" });
  const filters = (input: Parameters<typeof workKeys.issues>[1]) => listFilters(workKeys.issues(ws, input));
  expect(matchesIssue(labelled, filters({ labelId: "bug" }))).toBe(true);
  expect(matchesIssue(labelled, filters({ labelId: "ui" }))).toBe(false);
  expect(matchesIssue(card, filters({ labelId: "bug" }))).toBe(false);
  expect(matchesIssue(card, filters({ typeKey: "task" }))).toBe(true);
  expect(matchesIssue(card, filters({ typeKey: "bug" }))).toBe(false);
  expect(matchesIssue(bugIssue, filters({ typeKey: "bug" }))).toBe(true);
  expect(matchesIssue(bugIssue, filters({ typeKey: "task" }))).toBe(false);
  expect(matchesIssue(card, filters({ creator: "member:user" }))).toBe(true);
  expect(matchesIssue(card, filters({ creator: "agent:user" }))).toBe(false);
});

test("rolling date-window filters keep literal tokens in query keys, serialize query params, and match timestamps", async () => {
  const { matchesIssue, listFilters } = await import("./cache");
  const { issueListPath } = await import("./schema");
  const key = workKeys.issues(ws, { statusKey: "todo", createdWindow: "7d", updatedWindow: "24h" });
  expect(key).toEqual(["ws", ws, "issues", { statusKey: ["todo"], createdWindow: "7d", updatedWindow: "24h" }]);
  expect(issueListPath({ statusKey: "todo", createdWindow: "7d", updatedWindow: "24h" }))
    .toBe("/api/issues?status_key=todo&created_window=7d&updated_window=24h");

  const now = Date.now();
  const recentIso = new Date(now - 2 * 60 * 60 * 1000).toISOString();
  const fiveDaysAgoIso = new Date(now - 5 * 24 * 60 * 60 * 1000).toISOString();
  const fortyDaysAgoIso = new Date(now - 40 * 24 * 60 * 60 * 1000).toISOString();

  const freshIssue = IssueSchema.parse({ ...row("fresh"), created_at: fiveDaysAgoIso, updated_at: recentIso });
  const staleIssue = IssueSchema.parse({ ...row("stale"), created_at: fortyDaysAgoIso, updated_at: fortyDaysAgoIso });
  const filters = (input: Parameters<typeof workKeys.issues>[1]) => listFilters(workKeys.issues(ws, input));

  expect(matchesIssue(freshIssue, filters({ createdWindow: "7d", updatedWindow: "24h" }))).toBe(true);
  expect(matchesIssue(freshIssue, filters({ createdWindow: "24h" }))).toBe(false);
  expect(matchesIssue(staleIssue, filters({ createdWindow: "30d" }))).toBe(false);
  expect(matchesIssue(staleIssue, filters({ createdWindow: "90d" }))).toBe(true);
});
