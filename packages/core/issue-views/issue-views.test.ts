import { MutationObserver, QueryClient, type QueryKey } from "@tanstack/react-query";
import { beforeEach, expect, test, vi } from "vitest";
import { ApiError, createApiClient } from "../api/index";
import { applyRealtimeEvents } from "../realtime/sync";
import { workKeys } from "../workspace/work-keys";
import {
  useCreateSavedIssueViewMutation, useDeleteSavedIssueViewMutation, useUpdateSavedIssueViewMutation,
} from "./mutations";
import { savedIssueViewQueryOptions, savedIssueViewsQueryOptions } from "./queries";
import {
  SavedIssueViewListSchema, SavedIssueViewSchema, issueViewSnapshot, sameIssueViewSnapshot, type IssueViewSnapshot,
} from "./schema";

let queryClient: QueryClient;

// Use the real observer to execute mutation callbacks without a DOM renderer.
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => queryClient,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => {
    const observer = new MutationObserver(queryClient, options);
    return { mutateAsync: observer.mutate };
  },
}));

const ws = "ws-1";
const time = "2026-11-28T01:00:00Z";
const wire = {
  id: "view-1", name: "Triage", project_id: null, layout: "list",
  filters: {
    q: "login", project_id: "atlas", assignee: "member:alice", priority: "high", label_id: "bug",
    status_keys: ["todo"], hidden_columns: ["cancelled"],
  },
  unavailable_filters: ["label_id", "status_keys"], shared: true, owner: { id: "alice", name: "Alice" }, mine: true,
  created_at: time, updated_at: time,
};
const view = {
  id: "view-1", name: "Triage", projectId: null, layout: "list",
  filters: { q: "login", projectId: "atlas", assignee: "member:alice", priority: "high", labelId: "bug", statusKey: ["todo"] },
  hiddenColumns: ["cancelled"], unavailableFilters: ["labelId", "statusKey"], shared: true,
  owner: { id: "alice", name: "Alice" }, mine: true, createdAt: time, updatedAt: time,
};

beforeEach(() => {
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
});

function client(response: () => Response) {
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async () => response());
  return { fetch, api: createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws }) };
}

function sent(fetch: ReturnType<typeof client>["fetch"]) {
  const [url, init] = fetch.mock.calls[0] ?? [];
  return {
    url: String(url), method: init?.method,
    body: typeof init?.body === "string" ? JSON.parse(init.body) as unknown : undefined,
  };
}

test("saved view schema maps the wire shape onto the toolbar filters", () => {
  expect(SavedIssueViewSchema.parse(wire)).toEqual(view);
  expect(SavedIssueViewListSchema.parse({ views: [wire] })).toEqual({ views: [view] });

  const withType = SavedIssueViewSchema.parse({
    ...wire,
    filters: { ...wire.filters, type_key: "bug" },
    unavailable_filters: ["type_key"],
  });
  expect(withType.filters.typeKey).toBe("bug");
  expect(withType.unavailableFilters).toEqual(["typeKey"]);
});

test("saved view schema tolerates missing optional fields and values this client cannot express", () => {
  const parsed = SavedIssueViewSchema.parse({
    id: "view-2", name: "Sparse", layout: "calendar", shared: false, owner: { id: "bob", name: "Bob" }, mine: false,
    filters: { assignee: "team:1", priority: "critical", sort: "updated" }, unavailable_filters: ["project_id", "assignee", "later"],
    created_at: time, updated_at: time,
  });
  expect(parsed).toMatchObject({
    projectId: null, layout: "board", filters: { statusKey: [] }, hiddenColumns: [], unavailableFilters: ["projectId", "assignee"],
  });
  expect(parsed.filters).toEqual({ statusKey: [] });
  expect(() => SavedIssueViewSchema.parse({ ...wire, filters: undefined })).toThrow();
});

test("saved view requests send workspace-scoped methods, paths and bodies", async () => {
  const snapshot: IssueViewSnapshot = {
    layout: "list", hiddenColumns: ["cancelled"],
    filters: { q: " login ", projectId: "atlas", assignee: "member:alice", priority: "high", labelId: "bug", statusKey: ["todo"] },
  };
  const filters = {
    q: "login", project_id: "atlas", assignee: "member:alice", priority: "high", label_id: "bug",
    status_keys: ["todo"], hidden_columns: ["cancelled"],
  };
  const list = client(() => Response.json({ views: [wire] }));
  await expect(list.api.listIssueViews()).resolves.toEqual({ views: [view] });
  expect(sent(list.fetch)).toEqual({ url: "https://baton.test/api/issue-views", method: "GET", body: undefined });
  const scoped = client(() => Response.json({ views: [] }));
  await scoped.api.listIssueViews("a/b");
  expect(sent(scoped.fetch).url).toBe("https://baton.test/api/issue-views?project_id=a%2Fb");
  const get = client(() => Response.json(wire));
  await expect(get.api.getIssueView("a/b")).resolves.toEqual(view);
  expect(sent(get.fetch)).toMatchObject({ url: "https://baton.test/api/issue-views/a%2Fb", method: "GET" });

  const create = client(() => Response.json(wire, { status: 201 }));
  await expect(create.api.createIssueView({ name: "Triage", shared: true, snapshot })).resolves.toEqual(view);
  expect(sent(create.fetch)).toEqual({
    url: "https://baton.test/api/issue-views", method: "POST", body: { name: "Triage", shared: true, layout: "list", filters },
  });
  // The project page already fixes the project, so its views never carry a project filter.
  const project = client(() => Response.json(wire, { status: 201 }));
  await project.api.createIssueView({ name: "Sprint", projectId: "atlas", snapshot: { ...snapshot, filters: { q: "" } } });
  expect(sent(project.fetch).body).toEqual({
    name: "Sprint", project_id: "atlas", layout: "list", filters: { status_keys: [], hidden_columns: ["cancelled"] },
  });

  const rename = client(() => Response.json(wire));
  await rename.api.updateIssueView("view-1", { name: "Renamed" });
  expect(sent(rename.fetch)).toEqual({ url: "https://baton.test/api/issue-views/view-1", method: "PATCH", body: { name: "Renamed" } });
  const share = client(() => Response.json(wire));
  await share.api.updateIssueView("view-1", { shared: false });
  expect(sent(share.fetch).body).toEqual({ shared: false });
  const update = client(() => Response.json(wire));
  await update.api.updateIssueView("view-1", { snapshot });
  expect(sent(update.fetch).body).toEqual({ layout: "list", filters });
  const remove = client(() => new Response(null, { status: 204 }));
  await expect(remove.api.deleteIssueView("view-1")).resolves.toBeUndefined();
  expect(sent(remove.fetch)).toMatchObject({ url: "https://baton.test/api/issue-views/view-1", method: "DELETE" });
});

test("a duplicate view name surfaces the server code and field", async () => {
  const { api } = client(() => Response.json({ error: { code: "issue_view_name_taken", message: "taken", field: "name" } }, { status: 409 }));
  const error = await api.createIssueView({ name: "Triage", snapshot: { layout: "board", hiddenColumns: [], filters: {} } })
    .catch((cause: unknown) => cause);
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ status: 409, code: "issue_view_name_taken", field: "name" });
});

test("a snapshot reads one page's filters and drops the project filter on a project page", () => {
  const state = {
    view: "list" as const, hiddenColumns: ["cancelled"],
    filters: { workspace: { projectId: "atlas", q: "a" }, projects: { atlas: { projectId: "boreal", priority: "high" as const } } },
  };
  expect(issueViewSnapshot(state, undefined)).toEqual({ layout: "list", hiddenColumns: ["cancelled"], filters: { projectId: "atlas", q: "a" } });
  expect(issueViewSnapshot(state, "atlas")).toEqual({ layout: "list", hiddenColumns: ["cancelled"], filters: { priority: "high" } });
  expect(issueViewSnapshot(state, "boreal")).toEqual({ layout: "list", hiddenColumns: ["cancelled"], filters: {} });
});

test("snapshots compare by meaning, not by order or empty values", () => {
  const base: IssueViewSnapshot = { layout: "board", hiddenColumns: ["done", "cancelled"], filters: { q: "login", statusKey: ["todo", "review"] } };
  expect(sameIssueViewSnapshot(base, {
    layout: "board", hiddenColumns: ["cancelled", "done"],
    filters: { q: " login ", statusKey: ["review", "todo"], projectId: undefined, labelId: undefined },
  })).toBe(true);
  expect(sameIssueViewSnapshot({ ...base, filters: {} }, { ...base, filters: { q: "  ", statusKey: [] } })).toBe(true);
  for (const changed of [
    { ...base, layout: "list" as const },
    { ...base, hiddenColumns: ["done"] },
    { ...base, filters: { ...base.filters, q: "logout" } },
    { ...base, filters: { ...base.filters, statusKey: ["todo"] } },
    { ...base, filters: { ...base.filters, priority: "high" as const } },
    { ...base, filters: { ...base.filters, assignee: "none" as const } },
    { ...base, filters: { ...base.filters, labelId: "bug" } },
    { ...base, filters: { ...base.filters, typeKey: "incident" } },
    { ...base, filters: { ...base.filters, projectId: "none" } },
  ]) {
    expect(sameIssueViewSnapshot(base, changed)).toBe(false);
  }
});

test("view queries use page-scoped keys", () => {
  const { api } = client(() => Response.json({ views: [] }));
  expect(savedIssueViewsQueryOptions(api, ws).queryKey).toEqual(workKeys.issueViews(ws));
  expect(savedIssueViewsQueryOptions(api, ws, "atlas").queryKey).toEqual(workKeys.issueViews(ws, "atlas"));
  expect(workKeys.issueViews(ws)).not.toEqual(workKeys.issueViews(ws, "atlas"));
  expect(savedIssueViewQueryOptions(api, ws, "view-1").queryKey).toEqual(workKeys.issueView(ws, "view-1"));
});

function seed() {
  const keys: QueryKey[] = [
    workKeys.issueViews(ws),
    workKeys.issueViews(ws, "atlas"),
    workKeys.issueView(ws, "view-1"),
    workKeys.issues(ws, { statusKey: "todo", sort: "position" }),
    workKeys.labels(ws),
    workKeys.issueViews("ws-2"),
  ];
  for (const key of keys) queryClient.setQueryData(key, "initial");
  return keys;
}
const invalidated = (keys: QueryKey[]) => keys.filter(key => queryClient.getQueryState(key)?.isInvalidated);

test("view writes refresh the view lists of every page and nothing else", async () => {
  const snapshot: IssueViewSnapshot = { layout: "board", hiddenColumns: [], filters: {} };
  let keys = seed();
  const create = client(() => Response.json(wire, { status: 201 }));
  await useCreateSavedIssueViewMutation(create.api, ws).mutateAsync({ name: "Triage", snapshot });
  expect(invalidated(keys)).toEqual(keys.slice(0, 3));
  queryClient.clear();
  keys = seed();
  const update = client(() => Response.json(wire));
  await useUpdateSavedIssueViewMutation(update.api, ws).mutateAsync({ id: "view-1", input: { shared: true } });
  expect(invalidated(keys)).toEqual(keys.slice(0, 3));
  queryClient.clear();
  keys = seed();
  const remove = client(() => new Response(null, { status: 204 }));
  await useDeleteSavedIssueViewMutation(remove.api, ws).mutateAsync("view-1");
  expect(invalidated(keys)).toEqual(keys.slice(0, 3));
});

test("issue_view:changed and project:deleted refresh saved views in the matching workspace", () => {
  const event = (type: string, workspace_id = ws) => ({ type, workspace_id, actor: null, payload: { id: "view-1" } });
  let keys = seed();
  applyRealtimeEvents(queryClient, ws, [event("issue_view:changed", "ws-2")]);
  expect(invalidated(keys)).toEqual([]);
  applyRealtimeEvents(queryClient, ws, [event("issue_view:changed")]);
  expect(invalidated(keys)).toEqual(keys.slice(0, 3));
  queryClient.clear();
  keys = seed();
  // Deleting a project removes the views saved on its page.
  applyRealtimeEvents(queryClient, ws, [event("project:deleted")]);
  expect(invalidated(keys).slice(0, 3)).toEqual(keys.slice(0, 3));
});

test("saved views round-trip created_window and updated_window, omit unset windows, and compare snapshots", async () => {
  const parsed = SavedIssueViewSchema.parse({
    ...wire,
    filters: { ...wire.filters, created_window: "7d", updated_window: "24h" },
  });
  expect(parsed.filters.createdWindow).toBe("7d");
  expect(parsed.filters.updatedWindow).toBe("24h");

  // Unknown window values gracefully fall back to undefined instead of throwing.
  const unknownWindow = SavedIssueViewSchema.parse({
    ...wire,
    filters: { status_keys: [], hidden_columns: [], created_window: "365d", updated_window: "1h" },
  });
  expect(unknownWindow.filters).toEqual({ statusKey: [] });

  const propertyValues = SavedIssueViewSchema.parse({
    ...wire,
    filters: { status_keys: [], hidden_columns: [], property_values: { "6f1c2b9e-0000-4000-8000-000000000001": ["high"] } },
  });
  expect(propertyValues.filters.propertyValues).toEqual({ "6f1c2b9e-0000-4000-8000-000000000001": ["high"] });
  const malformedProperties = SavedIssueViewSchema.parse({
    ...wire,
    filters: { status_keys: [], hidden_columns: [], property_values: ["high"] },
  });
  expect(malformedProperties.filters).toEqual({ statusKey: [] });

  const withWindows: IssueViewSnapshot = {
    layout: "board",
    hiddenColumns: [],
    filters: { createdWindow: "30d", updatedWindow: "7d" },
  };
  const create = client(() => Response.json(wire, { status: 201 }));
  await create.api.createIssueView({ name: "Recent", snapshot: withWindows });
  expect(sent(create.fetch).body).toEqual({
    name: "Recent",
    layout: "board",
    filters: {
      created_window: "30d",
      updated_window: "7d",
      status_keys: [],
      hidden_columns: [],
    },
  });

  const withoutWindows = client(() => Response.json(wire, { status: 201 }));
  await withoutWindows.api.createIssueView({
    name: "AllTime",
    snapshot: { layout: "board", hiddenColumns: [], filters: {} },
  });
  const emptyBodyFilters = (sent(withoutWindows.fetch).body as { filters: Record<string, unknown> }).filters;
  expect("created_window" in emptyBodyFilters).toBe(false);
  expect("updated_window" in emptyBodyFilters).toBe(false);

  expect(sameIssueViewSnapshot(withWindows, { ...withWindows })).toBe(true);
  expect(
    sameIssueViewSnapshot(withWindows, {
      ...withWindows,
      filters: { createdWindow: "90d", updatedWindow: "7d" },
    }),
  ).toBe(false);
  expect(
    sameIssueViewSnapshot(withWindows, {
      ...withWindows,
      filters: { createdWindow: "30d", updatedWindow: undefined },
    }),
  ).toBe(false);
});

test("saved views round-trip custom card_properties and card_updated_at and tolerate malformed values", async () => {
  const withUpdatedOnly = SavedIssueViewSchema.parse({
    ...wire,
    filters: { status_keys: [], hidden_columns: [], card_properties: [], card_updated_at: true },
  });
  expect(withUpdatedOnly.cardProperties).toEqual(["updatedAt"]);

  const explicitEmpty = SavedIssueViewSchema.parse({
    ...wire,
    filters: { status_keys: [], hidden_columns: [], card_properties: [] },
  });
  expect(explicitEmpty.cardProperties).toEqual([]);

  const malformed = SavedIssueViewSchema.parse({
    ...wire,
    filters: { status_keys: [], hidden_columns: [], card_properties: ["bogus"], card_updated_at: "yes" },
  });
  expect(malformed.cardProperties).toBeUndefined();

  const customCreate = client(() => Response.json(wire, { status: 201 }));
  await customCreate.api.createIssueView({
    name: "Minimal",
    snapshot: { layout: "board", hiddenColumns: [], filters: {}, cardProperties: ["assignee", "updatedAt"] },
  });
  expect((sent(customCreate.fetch).body as { filters: Record<string, unknown> }).filters).toMatchObject({
    card_properties: ["assignee"],
    card_updated_at: true,
  });

  const emptyCreate = client(() => Response.json(wire, { status: 201 }));
  await emptyCreate.api.createIssueView({
    name: "Bare",
    snapshot: { layout: "board", hiddenColumns: [], filters: {}, cardProperties: [] },
  });
  const emptyFilters = (sent(emptyCreate.fetch).body as { filters: Record<string, unknown> }).filters;
  expect(emptyFilters.card_properties).toEqual([]);
  expect("card_updated_at" in emptyFilters).toBe(false);
});
