// @vitest-environment node
import { MutationObserver, QueryClient, type QueryKey, type FetchQueryOptions } from "@tanstack/react-query";
import { beforeEach, expect, test, vi } from "vitest";
import {
  activitiesQueryOptions, commentsQueryOptions, createApiClient, issueAttachmentsQueryOptions, pinsQueryOptions,
  PinListSchema, useCreateCommentMutation, useUpdateCommentMutation, useDeleteCommentMutation,
  useDeleteAttachmentMutation, useCreatePinMutation, useDeletePinMutation,
  useReorderPinsMutation, workKeys, type CommentList, type PinList,
} from "../index";

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => {
    const observer = new MutationObserver(client, options);
    return { mutateAsync: observer.mutate };
  },
}));

const ws = "workspace";
const issueId = "issue";
const id = "comment";
const time = "2026-11-27T01:00:00Z";
const file = { id: "file", filename: "notes.txt", size: 5, content_type: "text/plain", url: "/file", created_at: time };
const comment = {
  id, issue_id: issueId, root_id: null, reply_to_id: null, author: { id: "member", type: "member" }, body: "Note",
  is_note: false, mentions: [], revision: 1, deleted: false, created_at: time, updated_at: time, attachments: [file],
};
const pin = { id: "pin", item_type: "issue", item_id: issueId, title: "Issue", identifier: "BAT-1",
  icon: null, position: 4, created_at: time };
const otherPin = { ...pin, id: "other-pin", item_id: "other-issue", identifier: "BAT-2", position: 9 };
const pins = () => workKeys.pins(ws);

function apiWithFetch() {
  const fetch = vi.fn<typeof globalThis.fetch>();
  return { api: createApiClient({ baseUrl: "", fetch }), fetch };
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});

function seed() {
  const thread = workKeys.comments(ws, issueId);
  const index = workKeys.issueAttachments(ws, issueId);
  const detail = workKeys.issue(ws, issueId);
  const alias = workKeys.issue(ws, "BAT-1");
  for (const key of [thread, index, detail, alias, workKeys.issue(ws, "other"), workKeys.issues(ws, {}),
    workKeys.comments(ws, "other"), workKeys.activities(ws, issueId), workKeys.issueAttachments(ws, "other"),
    workKeys.comments("other", issueId), pins(), workKeys.pins("other")]) {
    client.setQueryData(key, { id: key === detail || key === alias ? issueId : "other" });
  }
  client.setQueryData<CommentList>(thread, { comments: [], truncated: false });
  return { thread, index, detail, alias };
}

function expectInvalidations(...keys: QueryKey[]) {
  expect(client.getQueryCache().getAll().filter(query => query.state.isInvalidated).map(query => query.queryKey))
    .toEqual(expect.arrayContaining(keys));
  expect(client.getQueryCache().getAll().filter(query => query.state.isInvalidated)).toHaveLength(keys.length);
}

test("query options use UUID and workspace keys and preserve truncation", async () => {
  const { api, fetch } = apiWithFetch();
  const verify = async <T, TKey extends QueryKey>(options: FetchQueryOptions<T, Error, T, TKey>, key: QueryKey, data: T) => {
    expect(options.queryKey).toEqual(key);
    expect(await client.fetchQuery(options)).toEqual(data);
  };
  fetch.mockResolvedValueOnce(Response.json({ comments: [] }));
  await verify(commentsQueryOptions(api, ws, issueId), ["ws", ws, "comments", issueId], { comments: [], truncated: false });
  fetch.mockResolvedValueOnce(Response.json({ activities: [] }));
  await verify(activitiesQueryOptions(api, ws, issueId), ["ws", ws, "activities", issueId], { activities: [], truncated: false });
  fetch.mockResolvedValueOnce(Response.json({ attachments: [] }, { headers: { "X-Baton-Truncated": "true" } }));
  await verify(issueAttachmentsQueryOptions(api, ws, issueId), ["ws", ws, "issue-attachments", issueId], { attachments: [], truncated: true });
  fetch.mockResolvedValueOnce(Response.json({ pins: [] }));
  await verify(pinsQueryOptions(api, ws), ["ws", ws, "pins"], { pins: [] });
});

test.each([false, true])("comment create invalidates the thread and conditionally the index (%s)", async attached => {
  const { thread, index } = seed();
  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(Response.json({
    comment: { ...comment, attachments: attached ? [file] : [] },
    triggered_runs: [],
    run_inputs: [],
  }));
  const saved = await useCreateCommentMutation(api, ws).mutateAsync({ issueId, input: { body: "Note", attachmentIds: attached ? ["file"] : [] } });
  expect(client.getQueryData<CommentList>(thread)?.comments).toEqual([saved.comment]);
  expectInvalidations(...(attached ? [thread, index] : [thread]));
});

test("useCreateCommentMutation returns triggeredRuns and runInputs and invalidates run caches", async () => {
  const { thread } = seed();
  const issueRunsKey = workKeys.issueRuns(ws, issueId);
  const runsKey = workKeys.runs(ws);
  const runInputsKey = workKeys.runInputs(ws, "run-1");
  for (const key of [issueRunsKey, runsKey, runInputsKey]) client.setQueryData(key, "before");

  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(Response.json({
    comment: { ...comment, attachments: [] },
    triggered_runs: [{
      id: "run-1",
      agent_id: "agent-1",
      status: "queued",
      wait_reason: "runtime_offline",
    }],
    run_inputs: [{
      id: "inp-1",
      run_id: "run-1",
      kind: "steer_comment",
      author_type: "member",
      author_id: "member",
      body: "Note",
      status: "pending",
      created_at: time,
    }],
  }));

  const response = await useCreateCommentMutation(api, ws).mutateAsync({ issueId, input: { body: "Note" } });
  expect(response.triggeredRuns).toMatchObject([{
    id: "run-1",
    agentId: "agent-1",
    status: "queued",
    waitReason: "runtime_offline",
  }]);
  expect(response.runInputs).toMatchObject([{ id: "inp-1", runId: "run-1", kind: "steer_comment" }]);
  expectInvalidations(thread, issueRunsKey, runsKey, runInputsKey);
});

test("comment edit invalidates only the thread since it cannot change attachments", async () => {
  const { thread } = seed();
  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(Response.json(comment));
  await useUpdateCommentMutation(api, ws).mutateAsync({ id, input: { body: "Note", revision: 1 } });
  expectInvalidations(thread);
});

test.each([false, true, undefined])("comment delete uses cached attachment information (%s)", async attached => {
  const { thread, index } = seed();
  const { api, fetch } = apiWithFetch();
  client.setQueryData(thread, { comments: attached === undefined ? [] : [{ id, attachments: attached ? [file] : [] }], truncated: false });
  fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
  await useDeleteCommentMutation(api, ws).mutateAsync({ issueId, id });
  expectInvalidations(...(attached === false ? [thread] : [thread, index]));
});

test("attachment delete invalidates both issue aliases, the index and the thread", async () => {
  const { thread, index, detail, alias } = seed();
  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
  await useDeleteAttachmentMutation(api, ws).mutateAsync({ issueId, id: file.id });
  expectInvalidations(thread, index, detail, alias);
});

test.each(["create", "delete"] as const)("%s pin affects only this workspace's pins", async operation => {
  seed();
  const { api, fetch } = apiWithFetch();
  const input = { itemType: "issue", itemId: issueId } as const;
  if (operation === "create") {
    fetch.mockResolvedValueOnce(Response.json(pin));
    await useCreatePinMutation(api, ws).mutateAsync(input);
  } else {
    fetch.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await useDeletePinMutation(api, ws).mutateAsync(input);
  }
  expectInvalidations(pins());
});

test("already_pinned invalidates the workspace's pins once and preserves the create error", async () => {
  seed();
  const invalidate = vi.spyOn(client, "invalidateQueries");
  const { api, fetch } = apiWithFetch();
  fetch.mockResolvedValueOnce(Response.json({ error: { code: "already_pinned", message: "Already pinned" } }, { status: 409 }));

  await expect(useCreatePinMutation(api, ws).mutateAsync({ itemType: "issue", itemId: issueId }))
    .rejects.toMatchObject({ status: 409, code: "already_pinned" });
  expect(invalidate).toHaveBeenCalledExactlyOnceWith({ queryKey: pins(), exact: true });
  expectInvalidations(pins());
});

test.each(["success", "changed set", "network"] as const)("pin reorder shows the requested order and settles on %s", async outcome => {
  seed();
  const { api, fetch } = apiWithFetch();
  const before = PinListSchema.parse({ pins: [pin, otherPin] });
  const after = { pins: [{ ...otherPin, position: 0 }, { ...pin, position: 1 }] };
  client.setQueryData(pins(), before);
  fetch.mockImplementationOnce(async () => {
    expect(client.getQueryData<PinList>(pins())?.pins.map(pin => pin.id)).toEqual([otherPin.id, pin.id]);
    if (outcome === "network") throw new Error("Offline");
    if (outcome === "changed set") {
      return Response.json({ error: { code: "validation", field: "ids", message: "Set changed" } }, { status: 400 });
    }
    return Response.json(after);
  });
  const promise = useReorderPinsMutation(api, ws).mutateAsync([otherPin.id, pin.id]);
  if (outcome === "success") {
    await expect(promise).resolves.toEqual(PinListSchema.parse(after));
    expect(client.getQueryData(pins())).toEqual(PinListSchema.parse(after));
  } else {
    await expect(promise).rejects.toMatchObject({ code: outcome === "network" ? "network" : "validation" });
    expect(client.getQueryData(pins())).toEqual(before);
  }
  expectInvalidations(pins());
});

test.each([false, true])("overlapping reorder failures roll back to the last confirmed order (first succeeds: %s)", async firstSucceeds => {
  const { api, fetch } = apiWithFetch();
  const before = PinListSchema.parse({ pins: [pin, otherPin] });
  const confirmed = { pins: [{ ...otherPin, title: "Renamed", position: 0 }, { ...pin, position: 1 }] };
  client.setQueryData(pins(), before);
  const deferResponse = () => {
    let respond!: (response: Response) => void;
    fetch.mockImplementationOnce(() => new Promise(resolve => { respond = resolve; }));
    return (response: Response) => respond(response);
  };
  const respondToFirst = deferResponse();
  const respondToSecond = deferResponse();
  const reorder = useReorderPinsMutation(api, ws);
  const error = () => Response.json({ error: { code: "internal", message: "Failed" } }, { status: 500 });
  const first = reorder.mutateAsync([otherPin.id, pin.id]).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  const second = reorder.mutateAsync([pin.id, otherPin.id]).catch((error: unknown) => error);
  await vi.waitFor(() => expect(client.getQueryData<PinList>(pins())?.pins[0]?.id).toBe(pin.id));
  respondToFirst(firstSucceeds ? Response.json(confirmed) : error());
  await first;
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(client.getQueryData<PinList>(pins())?.pins[0]?.id).toBe(pin.id);
  respondToSecond(error());
  await expect(second).resolves.toMatchObject({ code: "internal" });
  expect(client.getQueryData(pins())).toEqual(firstSucceeds ? PinListSchema.parse(confirmed) : before);
});

test("a pending reorder cannot write personal pins after the identity cache is cleared", async () => {
  const { api, fetch } = apiWithFetch();
  const before = PinListSchema.parse({ pins: [pin, otherPin] });
  client.setQueryData(pins(), before);
  let respond!: (response: Response) => void;
  fetch.mockImplementationOnce(() => new Promise(resolve => { respond = resolve; }));
  const pending = useReorderPinsMutation(api, ws).mutateAsync([otherPin.id, pin.id]);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  client.clear();
  respond(Response.json({ pins: [{ ...otherPin, position: 0 }, { ...pin, position: 1 }] }));
  await pending;
  expect(client.getQueryState(pins())).toBeUndefined();
});
