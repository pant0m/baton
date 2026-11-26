// @vitest-environment node
import { MutationObserver, QueryClient, type InfiniteData } from "@tanstack/react-query";
import { beforeEach, expect, expectTypeOf, test, vi } from "vitest";
import {
  ApiError, boardColumnQueryOptions, createApiClient, IssueSchema, issuesQueryOptions, workKeys,
  useArchiveStatusMutation, useCreateIssueMutation, useDeleteIssueMutation, useMoveIssueMutation,
  useUpdateIssueMutation, useUpdateProjectResourceMutation, useUpdateWorkflowMutation,
  type Issue, type IssueList, type MovedIssue,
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

  expect(list.queryKey).toEqual(["ws", ws, "issues", { statusKey: ["todo", "review"], sort: "number", limit: 1 }]);
  expect(board.queryKey).toEqual(["ws", ws, "issues", { projectId: "project", limit: 1, statusKey: "review", sort: "position" }]);
  const data = await client.fetchInfiniteQuery({ ...board, pages: 3 });
  expect(data.pageParams).toEqual([null, "next+/="]);
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    "https://baton.test/api/issues?project_id=project&status_key=review&sort=position&limit=1",
    "https://baton.test/api/issues?project_id=project&status_key=review&sort=position&limit=1&cursor=next%2B%2F%3D",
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
  expect(client.getQueryData(destination())).toEqual(pages([IssueSchema.parse(response), first, second]));
  expect(client.getQueryData(memberOnly)).toEqual(pages([IssueSchema.parse(response)]));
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

test("status archive refreshes the library and Default workflow only", async () => {
  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
  client.setQueryData(workKeys.statuses(ws), { statuses: [] });
  client.setQueryData(workKeys.workflows(ws), { workflows: [{ id: "default", isDefault: true }] });
  client.setQueryData(workKeys.workflow(ws, "default"), { id: "default", isDefault: true });
  client.setQueryData(workKeys.workflow(ws, "custom"), { id: "custom", isDefault: false });
  await useArchiveStatusMutation(api, ws).mutateAsync("review");
  for (const key of [workKeys.statuses(ws), workKeys.workflows(ws), workKeys.workflow(ws, "default")]) {
    expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  }
  expect(client.getQueryState(workKeys.workflow(ws, "custom"))?.isInvalidated).toBe(false);
});

test("workflow update writes its detail and refreshes its list", async () => {
  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(Response.json({
    id: "custom", name: "Updated", description: "", is_default: false, created_by: "user",
    created_at: time, updated_at: time, steps: [],
  }));
  client.setQueryData(workKeys.workflows(ws), { workflows: [] });
  client.setQueryData(workKeys.workflow(ws, "other"), { id: "other", isDefault: false });
  await useUpdateWorkflowMutation(api, ws).mutateAsync({ id: "custom", input: { name: "Updated", steps: [] } });
  expect(client.getQueryState(workKeys.workflows(ws))?.isInvalidated).toBe(true);
  expect(client.getQueryData(workKeys.workflow(ws, "custom"))).toMatchObject({ name: "Updated" });
  expect(client.getQueryState(workKeys.workflow(ws, "other"))?.isInvalidated).toBe(false);
});

test("resource update refreshes only that project's resources", async () => {
  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(Response.json({
    id: "resource", project_id: "project", kind: "repository", ref: { url: "https://baton.test/repo" },
    label: "Updated", position: 0, created_by: "user", created_at: time, updated_at: time,
  }));
  for (const key of [workKeys.projectResources(ws, "project"), workKeys.projectResources(ws, "other"), workKeys.projects(ws)]) {
    client.setQueryData(key, { resources: [] });
  }
  await useUpdateProjectResourceMutation(api, ws).mutateAsync({ projectId: "project", resourceId: "resource", input: { label: "Updated" } });
  expect(client.getQueryState(workKeys.projectResources(ws, "project"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.projectResources(ws, "other"))?.isInvalidated).toBe(false);
  expect(client.getQueryState(workKeys.projects(ws))?.isInvalidated).toBe(false);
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

test("a queued move uses the cache after an earlier move rolls back", async () => {
  const { api, fetch } = apiWithFetch();
  client.setQueryData(source(), pages([card]));
  client.setQueryData(destination(), pages([first]));
  let rejectFirst: (response: Response) => void = () => {};
  const firstResponse = new Promise<Response>(resolve => { rejectFirst = resolve; });
  fetch.mockReturnValueOnce(firstResponse)
    .mockImplementationOnce(async () => {
      expect(ids(source())).toEqual([["first", "card"]]);
      expect(ids(destination())).toEqual([[]]);
      return Response.json({ ...row("first", "todo", 13), rebalanced: false });
    });
  const firstMove = useMoveIssueMutation(api, ws).mutateAsync({
    id: card.id, input: { statusKey: "review", beforeId: null, afterId: null },
  }).catch((reason: unknown) => reason);
  await vi.waitFor(() => expect(ids(destination())).toEqual([["card", "first"]]));
  const secondMove = useMoveIssueMutation(api, ws).mutateAsync({
    id: first.id, input: { statusKey: "todo", beforeId: null, afterId: card.id },
  });
  expect(fetch).toHaveBeenCalledTimes(1);
  rejectFirst(Response.json({ error: { code: "stale_neighbours", message: "Moved" } }, { status: 409 }));
  await expect(firstMove).resolves.toMatchObject({ code: "stale_neighbours" });
  await secondMove;
  expect(ids(source())).toEqual([["first", "card"]]);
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
