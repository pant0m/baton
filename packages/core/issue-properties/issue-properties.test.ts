import { MutationObserver, QueryClient, type QueryKey } from "@tanstack/react-query";
import { beforeEach, expect, test, vi } from "vitest";
import { ApiError, createApiClient } from "../api/index";
import { useSetIssuePropertyValueMutation } from "../issues/mutations";
import { applyRealtimeEvents } from "../realtime/sync";
import { workKeys } from "../workspace/work-keys";
import {
  useArchiveIssuePropertyMutation, useCreateIssuePropertyMutation, useReorderIssuePropertiesMutation,
  useRestoreIssuePropertyMutation, useUpdateIssuePropertyMutation,
} from "./mutations";
import { issuePropertiesQueryOptions } from "./queries";
import {
  issuePropertiesForIssue, IssuePropertyListSchema, IssuePropertySchema, readIssuePropertyValue, type IssueProperty,
} from "./schema";

let queryClient: QueryClient;

// Use the real observer to run mutation callbacks without a DOM renderer.
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => queryClient,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => {
    const observer = new MutationObserver(queryClient, options);
    return { mutateAsync: observer.mutate };
  },
}));

const ws = "ws-1";
const time = "2026-12-05T01:00:00Z";
const wire = {
  id: "severity", name: "Severity", description: "How bad", kind: "select", options: ["Low", "High"], position: 0,
  archived_at: null, created_by: "user", created_at: time, updated_at: time,
};
const severity: IssueProperty = {
  id: "severity", name: "Severity", description: "How bad", kind: "select", options: ["Low", "High"], position: 0,
  archivedAt: null, createdAt: time, updatedAt: time,
};

beforeEach(() => {
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
});

function client(response: () => Response) {
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async () => response());
  return { fetch, api: createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "other" }) };
}

function sent(fetch: ReturnType<typeof client>["fetch"], call = 0) {
  const [url, init] = fetch.mock.calls[call] ?? [];
  return {
    url: String(url), method: init?.method,
    body: typeof init?.body === "string" ? JSON.parse(init.body) as unknown : undefined,
    workspace: new Headers(init?.headers).get("X-Workspace-ID"),
  };
}

test("property schema maps fields and survives older or newer servers", () => {
  expect(IssuePropertySchema.parse(wire)).toEqual(severity);
  expect(IssuePropertySchema.parse({ ...wire, kind: "rating", options: null, description: undefined, archived_at: time }))
    .toEqual({ ...severity, kind: "unknown", options: [], description: "", archivedAt: time });
  expect(IssuePropertyListSchema.parse({ issue_properties: null })).toEqual({ issueProperties: [] });
  expect(() => IssuePropertySchema.parse({ ...wire, id: 7 })).toThrow();
});

test("property requests use workspace-scoped methods, paths and bodies", async () => {
  const list = client(() => Response.json({ issue_properties: [wire] }));
  await expect(list.api.listIssueProperties({ workspaceId: ws })).resolves.toEqual({ issueProperties: [severity] });
  expect(sent(list.fetch)).toEqual({ url: "https://baton.test/api/issue-properties", method: "GET", body: undefined, workspace: ws });

  const create = client(() => Response.json(wire, { status: 201 }));
  await create.api.createIssueProperty({ name: "Severity", kind: "select", options: ["Low", "High"] }, { workspaceId: ws });
  expect(sent(create.fetch)).toEqual({
    url: "https://baton.test/api/issue-properties", method: "POST", workspace: ws,
    body: { name: "Severity", kind: "select", options: ["Low", "High"] },
  });

  const update = client(() => Response.json(wire));
  await update.api.updateIssueProperty("a/b", { description: "" }, { workspaceId: ws });
  expect(sent(update.fetch)).toMatchObject({ url: "https://baton.test/api/issue-properties/a%2Fb", method: "PATCH", body: { description: "" } });

  const reorder = client(() => Response.json({ issue_properties: [wire] }));
  await reorder.api.reorderIssueProperties(["b", "a"], { workspaceId: ws });
  expect(sent(reorder.fetch)).toMatchObject({ url: "https://baton.test/api/issue-properties/reorder", method: "POST", body: { ids: ["b", "a"] } });

  for (const action of ["archive", "restore"] as const) {
    const call = client(() => Response.json(wire));
    await (action === "archive" ? call.api.archiveIssueProperty("p1", { workspaceId: ws }) : call.api.restoreIssueProperty("p1", { workspaceId: ws }));
    expect(sent(call.fetch)).toMatchObject({ url: `https://baton.test/api/issue-properties/p1/${action}`, method: "POST", workspace: ws });
  }
});

test("property limit and name conflicts surface the server codes", async () => {
  for (const code of ["issue_property_limit", "issue_property_name_taken"]) {
    const { api } = client(() => Response.json({ error: { code, message: code } }, { status: 409 }));
    const error = await api.createIssueProperty({ name: "Severity", kind: "text" }).catch((cause: unknown) => cause);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 409, code });
  }
});

test("properties query keys include the workspace", () => {
  const { api } = client(() => Response.json({ issue_properties: [] }));
  expect(issuePropertiesQueryOptions(api, ws).queryKey).toEqual(workKeys.issueProperties(ws));
  expect(workKeys.issueProperties(ws)).not.toEqual(workKeys.issueProperties("ws-2"));
});

const invalidated = (keys: QueryKey[]) => keys.filter(key => queryClient.getQueryState(key)?.isInvalidated);

function seed() {
  const keys: QueryKey[] = [
    workKeys.issueProperties(ws),
    workKeys.issues(ws, { statusKey: "todo", sort: "position" }),
    workKeys.issue(ws, "ACM-1"),
    workKeys.issueProperties("ws-2"),
  ];
  for (const key of keys) queryClient.setQueryData(key, "initial");
  return keys;
}

test("definition writes refresh only this workspace's property list", async () => {
  const mutations = [
    (api: ReturnType<typeof client>["api"]) => useCreateIssuePropertyMutation(api, ws).mutateAsync({ name: "Severity", kind: "text" }),
    (api: ReturnType<typeof client>["api"]) => useUpdateIssuePropertyMutation(api, ws).mutateAsync({ id: "p1", input: { name: "Impact" } }),
    (api: ReturnType<typeof client>["api"]) => useArchiveIssuePropertyMutation(api, ws).mutateAsync("p1"),
    (api: ReturnType<typeof client>["api"]) => useRestoreIssuePropertyMutation(api, ws).mutateAsync("p1"),
  ];
  for (const mutate of mutations) {
    queryClient.clear();
    const keys = seed();
    const { api, fetch } = client(() => Response.json(wire));
    await mutate(api);
    expect(sent(fetch).workspace).toBe(ws);
    expect(invalidated(keys)).toEqual([workKeys.issueProperties(ws)]);
  }
});

test("reordering shows the new order at once and rolls back when the server refuses", async () => {
  const key = workKeys.issueProperties(ws);
  const estimate = { ...severity, id: "estimate", name: "Estimate", kind: "number" as const, options: [], position: 1 };
  queryClient.setQueryData(key, { issueProperties: [severity, estimate] });
  let respond: (response: Response) => void = () => undefined;
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(() => new Promise<Response>(resolve => { respond = resolve; }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws });
  const pending = useReorderIssuePropertiesMutation(api, ws).mutateAsync(["estimate", "severity"]);
  await vi.waitFor(() => {
    const list = queryClient.getQueryData<{ issueProperties: IssueProperty[] }>(key);
    expect(list?.issueProperties.map(item => [item.id, item.position])).toEqual([["severity", 1], ["estimate", 0]]);
  });
  respond(Response.json({ error: { code: "validation", message: "stale", field: "ids" } }, { status: 400 }));
  await expect(pending).rejects.toBeInstanceOf(ApiError);
  expect(queryClient.getQueryData<{ issueProperties: IssueProperty[] }>(key)?.issueProperties.map(item => item.position)).toEqual([0, 1]);
});

const issueWire = {
  id: "issue-1", number: 1, identifier: "ACM-1", title: "Issue", description: "", status_key: "todo", priority: "none",
  assignee: null, creator: { type: "member", id: "user" }, project_id: null, parent_id: null, start_date: null, due_date: null,
  position: 0, revision: 1, created_at: time, updated_at: time, sub_issue_count: 0, sub_issue_done_count: 0, labels: [],
  property_values: { severity: "High" }, attachments: [], reactions: [], duplicates: [],
};

test("setting a value sends it, writes the returned issue and keeps older servers' issues readable", async () => {
  const { api, fetch } = client(() => Response.json(issueWire));
  const issue = await useSetIssuePropertyValueMutation(api, ws).mutateAsync({ issueId: "ACM-1", propertyId: "severity", value: "High" });
  expect(sent(fetch)).toEqual({
    url: "https://baton.test/api/issues/ACM-1/properties/severity", method: "PUT", body: { value: "High" }, workspace: ws,
  });
  expect(issue.propertyValues).toEqual({ severity: "High" });
  expect(queryClient.getQueryData(workKeys.issue(ws, "issue-1"))).toEqual(issue);

  const clear = client(() => Response.json({ ...issueWire, property_values: undefined }));
  const cleared = await useSetIssuePropertyValueMutation(clear.api, ws).mutateAsync({ issueId: "ACM-1", propertyId: "severity", value: null });
  expect(sent(clear.fetch).body).toEqual({ value: null });
  expect(cleared.propertyValues).toEqual({});
});

test("issue_property:changed refreshes the definitions of the matching workspace only", () => {
  const keys = seed();
  const event = (workspace_id: string) => ({ type: "issue_property:changed", workspace_id, actor: null, payload: {} });
  applyRealtimeEvents(queryClient, ws, [event("ws-2")]);
  expect(invalidated(keys)).toEqual([]);
  applyRealtimeEvents(queryClient, ws, [event(ws)]);
  expect(invalidated(keys)).toEqual([workKeys.issueProperties(ws)]);
});

test("stored values are read by kind and mismatched JSON reads as unset", () => {
  const kind = (value: IssueProperty["kind"]) => ({ kind: value });
  expect(readIssuePropertyValue(kind("select"), "High")).toEqual({ kind: "select", value: "High" });
  expect(readIssuePropertyValue(kind("number"), 3.5)).toEqual({ kind: "number", value: 3.5 });
  expect(readIssuePropertyValue(kind("checkbox"), false)).toEqual({ kind: "checkbox", value: false });
  expect(readIssuePropertyValue(kind("date"), "2026-12-31")).toEqual({ kind: "date", value: "2026-12-31" });
  expect(readIssuePropertyValue(kind("multi_select"), ["a", "b"])).toEqual({ kind: "multi_select", value: ["a", "b"] });
  expect(readIssuePropertyValue(kind("actor"), { type: "agent", id: "a1" })).toEqual({ kind: "actor", value: { type: "agent", id: "a1" } });
  expect(readIssuePropertyValue(kind("multi_actor"), [{ type: "member", id: "u1" }]))
    .toEqual({ kind: "multi_actor", value: [{ type: "member", id: "u1" }] });
  for (const [value, raw] of [
    ["number", "3"], ["checkbox", "true"], ["date", "2026-02-30"], ["actor", { type: "squad", id: "s" }],
    ["multi_select", "a"], ["unknown", "x"], ["text", undefined], ["text", null],
  ] as const) {
    expect(readIssuePropertyValue(kind(value), raw)).toBeUndefined();
  }
});

test("an issue shows active properties in order, then archived ones it still has a value for", () => {
  const archived = { ...severity, id: "old", name: "Old", archivedAt: time };
  const unused = { ...severity, id: "unused", name: "Unused", archivedAt: time };
  const later = { ...severity, id: "later", name: "Later", position: 5 };
  const first = { ...severity, id: "first", name: "First", position: 1 };
  expect(issuePropertiesForIssue([archived, later, unused, first], { old: "x" }).map(item => item.id))
    .toEqual(["first", "later", "old"]);
});
