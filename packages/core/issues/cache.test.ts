// @vitest-environment node
import { InfiniteQueryObserver, MutationObserver, QueryClient, QueryObserver, type InfiniteData } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, expectTypeOf, test, vi } from "vitest";
import {
  ApiError, boardColumnQueryOptions, createApiClient, IssueSchema, issuesQueryOptions, slotNeighbours, workKeys,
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
  expect(client.getQueryData(workKeys.issue(ws, card.identifier))).toEqual(IssueSchema.parse(response));
  expect(client.getQueryData(workKeys.issue(ws, card.id))).toEqual(IssueSchema.parse(response));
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
    operation === "delete" ? undefined : operation === "create" ? card : { ...card, parentId: "new-parent", projectId: "new-project" },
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

test.each(["update", "delete"] as const)("%s without a cached issue only invalidates named keys and workspace issue lists", async operation => {
  const { api, fetch } = apiWithFetch();
  const detail = workKeys.issue(ws, card.identifier);
  const relatedProject = workKeys.project(ws, "project");
  const relatedChildren = workKeys.issueChildren(ws, "parent");
  const observer = new QueryObserver(client, { queryKey: detail, enabled: false });
  unsubscribe.push(observer.subscribe(() => {}));
  client.setQueryData(source(), pages([]));
  client.setQueryData(unrelated(), pages([]));
  for (const key of [relatedProject, relatedChildren, workKeys.projects(ws), workKeys.project(ws, "other"),
    workKeys.issueChildren(ws, "other-parent"), workKeys.projectWorkflowPreview(ws, "project", null)]) {
    client.setQueryData(key, { issues: [] });
  }
  client.setQueryData(workKeys.issue(ws, parent.id), parent);
  client.setQueryData(workKeys.issues("other", {}), pages([]));
  if (operation === "update") {
    fetch.mockResolvedValueOnce(Response.json(row("card")));
    await useUpdateIssueMutation(api, ws).mutateAsync({ id: card.identifier, input: { priority: "high" } });
    expect(client.getQueryData(detail)).toEqual(card);
  } else {
    fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await useDeleteIssueMutation(api, ws).mutateAsync(card.identifier);
  }
  const invalidated = client.getQueryCache().getAll().filter(query => query.state.isInvalidated).map(query => query.queryKey);
  expect(invalidated).toHaveLength(operation === "update" ? 5 : 3);
  expect(invalidated).toEqual(expect.arrayContaining([
    detail, source(), unrelated(), ...(operation === "update" ? [relatedProject, relatedChildren] : []),
  ]));
});

test.each(["update", "delete"] as const)("%s without any cached queries completes and invalidates the requested detail", async operation => {
  const { api, fetch } = apiWithFetch();
  const invalidate = vi.spyOn(client, "invalidateQueries");
  expect(client.getQueryCache().getAll()).toEqual([]);
  if (operation === "update") {
    fetch.mockResolvedValueOnce(Response.json(row("card")));
    await useUpdateIssueMutation(api, ws).mutateAsync({ id: card.identifier, input: { priority: "high" } });
  } else {
    fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await useDeleteIssueMutation(api, ws).mutateAsync(card.identifier);
  }
  expect(invalidate).toHaveBeenCalledWith({ queryKey: workKeys.issue(ws, card.identifier), exact: true });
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
