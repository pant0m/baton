// @vitest-environment node
import { MutationObserver, QueryClient, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  ApiError, createApiClient, IssueSchema, ProjectSchema, WorkflowSchema, projectWorkflowPreviewQueryOptions,
  useAddProjectResourceMutation, useArchiveStatusMutation, useCreateProjectMutation, useCreateStatusMutation,
  useCreateWorkflowMutation, useDeleteProjectMutation, useDeleteWorkflowMutation, useRemoveProjectResourceMutation,
  useReorderStatusesMutation, useUpdateProjectMutation, useUpdateProjectResourceMutation, useUpdateProjectWorkflowMutation,
  useUpdateStatusMutation, useUpdateWorkflowMutation, workKeys, type ApiClient,
} from "../index";

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

const ws = "workspace";
const time = "2026-11-27T09:23:45.123456+08:00";
const creator = { type: "member", id: "user" };
const project = {
  id: "project", name: "Delivery", icon: "", description: "", status: "in_progress", priority: "none",
  lead: null, start_date: null, target_date: null, workflow_id: "custom", uses_default: false,
  creator, created_at: time, updated_at: time, progress: { done: 0, total: 2, cancelled: 0, percent: 0 },
};
const resource = {
  id: "resource", project_id: "project", label: "Source", position: 0, created_by: "user",
  created_at: time, updated_at: time, kind: "repository", ref: { url: "https://baton.test/repo", git_ref: "main" },
};
const status = { key: "review", name: "Review", category: "started", color: "#abcdef", position: 2, is_builtin: false };
const workflow = {
  id: "custom", name: "Delivery", description: "", is_default: false, created_by: "user",
  created_at: time, updated_at: time, steps: [],
};
const issue = IssueSchema.parse({
  id: "issue", number: 12, identifier: "ACM-12", title: "Card", description: "", status_key: "review",
  priority: "none", assignee: null, creator, project_id: "project", parent_id: null,
  start_date: null, due_date: null, position: 0, revision: 1, created_at: time, updated_at: time,
  sub_issue_count: 0, sub_issue_done_count: 0,
});
const remap = { review: "todo" };
const replacement = { name: "Updated", description: "New steps", steps: [], remap };
const keys = {
  statuses: workKeys.statuses(ws),
  workflows: workKeys.workflows(ws),
  workflow: workKeys.workflow(ws, "custom"),
  defaultWorkflow: workKeys.workflow(ws, "default"),
  projects: workKeys.projects(ws),
  pins: workKeys.pins(ws),
  project: workKeys.project(ws, "project"),
  otherProject: workKeys.project(ws, "other"),
  resources: workKeys.projectResources(ws, "project"),
  preview: workKeys.projectWorkflowPreview(ws, "project", "custom"),
  defaultPreview: workKeys.projectWorkflowPreview(ws, "project", null),
  otherPreview: workKeys.projectWorkflowPreview(ws, "other", "custom"),
  issues: workKeys.issues(ws, {}),
  projectIssues: workKeys.issues(ws, { projectId: "project" }),
  unprojectedIssues: workKeys.issues(ws, { projectId: "none" }),
  issue: workKeys.issue(ws, "issue"),
  children: workKeys.issueChildren(ws, "parent"),
};
const affectedIssues = [keys.issues, keys.projectIssues, keys.issue, keys.children];

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  const defaultWorkflow = WorkflowSchema.parse({ ...workflow, id: "default", is_default: true, created_by: null });
  const parsedWorkflow = WorkflowSchema.parse(workflow);
  const parsedProject = ProjectSchema.parse(project);
  const otherProject = ProjectSchema.parse({ ...project, id: "other", workflow_id: "default", uses_default: true });
  const issues = { pages: [{ issues: [issue], nextCursor: null }], pageParams: [null] };
  client.setQueryData(keys.statuses, { statuses: [] });
  client.setQueryData(keys.workflows, { workflows: [parsedWorkflow, defaultWorkflow] });
  client.setQueryData(keys.workflow, parsedWorkflow);
  client.setQueryData(keys.defaultWorkflow, defaultWorkflow);
  client.setQueryData(keys.projects, { projects: [parsedProject, otherProject] });
  client.setQueryData(keys.project, parsedProject);
  client.setQueryData(keys.otherProject, otherProject);
  client.setQueryData(keys.issue, issue);
  client.setQueryData(keys.children, { issues: [issue], truncated: false });
  client.setQueryData(keys.issues, issues);
  client.setQueryData(keys.projectIssues, issues);
  for (const key of [keys.unprojectedIssues, workKeys.issues(ws, { projectId: "other" }), workKeys.issues("other", {})]) {
    client.setQueryData(key, { pages: [{ issues: [], nextCursor: null }], pageParams: [null] });
  }
  for (const key of [keys.preview, keys.defaultPreview, keys.otherPreview]) client.setQueryData(key, { missing: [] });
  for (const key of [keys.resources, workKeys.projectResources(ws, "other")]) client.setQueryData(key, { resources: [] });
  client.setQueryData(workKeys.statuses("other"), { statuses: [] });
});
afterEach(() => client.clear());

type Exchange = {
  method: string;
  path: string;
  body?: unknown;
  response?: unknown;
  status?: number;
};

function hookRequest({ method, path, body, response, status }: Exchange) {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(response === undefined
    ? new Response(null, { status: 204 })
    : Response.json(response, { status }));
  const api = createApiClient({ baseUrl: "https://baton.test", getWorkspaceId: () => ws, fetch });
  return {
    api,
    check() {
      expect(fetch).toHaveBeenCalledExactlyOnceWith(`https://baton.test/api${path}`, expect.objectContaining({
        method, body: body === undefined ? undefined : JSON.stringify(body),
      }));
      expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-Workspace-ID")).toBe(ws);
    },
  };
}

function cacheChanges() {
  const before = client.getQueryCache().getAll().map(query => [query.queryHash, query] as const);
  const oldData = new Map(before.map(([hash, query]) => [hash, query.state.data]));
  return (expected: { invalidated?: QueryKey[]; written?: QueryKey[]; removed?: QueryKey[] } = {}) => {
    const after = client.getQueryCache().getAll();
    const changes = {
      invalidated: after.filter(query => query.state.isInvalidated).map(query => query.queryKey),
      written: after.filter(query => query.state.data !== oldData.get(query.queryHash)).map(query => query.queryKey),
      removed: before.filter(([, query]) => !after.includes(query)).map(([, query]) => query.queryKey),
    };
    for (const change of ["invalidated", "written", "removed"] as const) {
      expect(changes[change].map(key => JSON.stringify(key)).sort()).toEqual(
        (expected[change] ?? []).map(key => JSON.stringify(key)).sort(),
      );
    }
  };
}

type HookCase = Exchange & { name: string; run: (api: ApiClient) => Promise<unknown> };

test.each<HookCase>([
  {
    name: "creates", method: "POST", path: "/projects", body: { name: "Updated" }, response: { ...project, name: "Updated" },
    run: api => useCreateProjectMutation(api, ws).mutateAsync({ name: "Updated" }),
  },
  {
    name: "updates", method: "PATCH", path: "/projects/project", body: { target_date: null },
    response: { ...project, target_date: null, name: "Updated" },
    run: api => useUpdateProjectMutation(api, ws).mutateAsync({ id: "project", input: { targetDate: null } }),
  },
])("$name a project and writes its detail while invalidating the project list", async ({ run, ...exchange }) => {
  const { api, check } = hookRequest(exchange);
  const expectCache = cacheChanges();
  await run(api);
  check();
  expectCache({ written: [keys.project], invalidated: [keys.projects] });
  expect(client.getQueryData(keys.project)).toEqual(ProjectSchema.parse(exchange.response));
});

test("deletes a project, removes its details and refreshes pins and affected issue views", async () => {
  const { api, check } = hookRequest({ method: "DELETE", path: "/projects/project" });
  for (const key of [keys.pins, workKeys.pins("other"), [...keys.pins, "nested"]]) {
    client.setQueryData(key, { pins: [] });
  }
  const expectCache = cacheChanges();
  await useDeleteProjectMutation(api, ws).mutateAsync("project");
  check();
  expectCache({
    removed: [keys.project, keys.resources, keys.preview, keys.defaultPreview],
    invalidated: [keys.projects, keys.pins, ...affectedIssues, keys.unprojectedIssues],
  });
});

test.each<HookCase>([
  {
    name: "adds", method: "POST", path: "/projects/project/resources",
    body: { kind: "repository", ref: resource.ref }, response: resource,
    run: api => useAddProjectResourceMutation(api, ws).mutateAsync({
      projectId: "project", input: { kind: "repository", ref: { url: resource.ref.url, gitRef: "main" } },
    }),
  },
  {
    name: "updates", method: "PATCH", path: "/projects/project/resources/resource", body: { label: "Updated" },
    response: { ...resource, label: "Updated" },
    run: api => useUpdateProjectResourceMutation(api, ws).mutateAsync({
      projectId: "project", resourceId: "resource", input: { label: "Updated" },
    }),
  },
  {
    name: "removes", method: "DELETE", path: "/projects/project/resources/resource",
    run: api => useRemoveProjectResourceMutation(api, ws).mutateAsync({ projectId: "project", resourceId: "resource" }),
  },
])("$name a resource and invalidates only that project's resources", async ({ run, ...exchange }) => {
  const { api, check } = hookRequest(exchange);
  const expectCache = cacheChanges();
  await run(api);
  check();
  expectCache({ invalidated: [keys.resources] });
});

test.each<HookCase & { changesDefault: boolean }>([
  {
    name: "creates", changesDefault: true, method: "POST", path: "/statuses",
    body: { name: "Review", category: "started" }, response: status,
    run: api => useCreateStatusMutation(api, ws).mutateAsync({ name: "Review", category: "started" }),
  },
  {
    name: "renames", changesDefault: false, method: "PATCH", path: "/statuses/review",
    body: { name: "Updated" }, response: { ...status, name: "Updated" },
    run: api => useUpdateStatusMutation(api, ws).mutateAsync({ key: "review", input: { name: "Updated" } }),
  },
  {
    name: "reorders", changesDefault: true, method: "PUT", path: "/statuses/order",
    body: { category: "started", keys: ["review"] },
    run: api => useReorderStatusesMutation(api, ws).mutateAsync({ category: "started", keys: ["review"] }),
  },
  {
    name: "archives", changesDefault: true, method: "DELETE", path: "/statuses/review",
    run: api => useArchiveStatusMutation(api, ws).mutateAsync("review"),
  },
])("$name statuses and invalidates the affected status and workflow keys", async ({ run, changesDefault, ...exchange }) => {
  const { api, check } = hookRequest(exchange);
  const expectCache = cacheChanges();
  await run(api);
  check();
  expectCache({ invalidated: [keys.statuses, ...(changesDefault ? [keys.workflows, keys.defaultWorkflow] : [])] });
});

test("creates a workflow, writes its detail and invalidates its list", async () => {
  const input = { name: "New workflow", steps: [] };
  const response = { ...workflow, id: "new-workflow", name: input.name };
  const detail = workKeys.workflow(ws, response.id);
  const { api, check } = hookRequest({ method: "POST", path: "/workflows", body: input, response });
  const expectCache = cacheChanges();
  await useCreateWorkflowMutation(api, ws).mutateAsync(input);
  check();
  expectCache({ written: [detail], invalidated: [keys.workflows] });
  expect(client.getQueryData(detail)).toEqual(WorkflowSchema.parse(response));
});

test("replaces a workflow with remap and refreshes affected previews, projects and issues", async () => {
  const response = { ...workflow, name: replacement.name, description: replacement.description };
  const { api, check } = hookRequest({ method: "PUT", path: "/workflows/custom", body: replacement, response });
  const expectCache = cacheChanges();
  await useUpdateWorkflowMutation(api, ws).mutateAsync({ id: "custom", input: replacement });
  check();
  expect(client.getQueryData(keys.workflow)).toEqual(WorkflowSchema.parse(response));
  expectCache({
    written: [keys.workflow],
    invalidated: [keys.workflows, keys.projects, keys.project, keys.preview, keys.defaultPreview, keys.otherPreview, ...affectedIssues],
  });
});

test("workflow replacement exposes steps_in_use details and leaves the cache intact", async () => {
  const input = { name: replacement.name, description: replacement.description, steps: [] };
  const { api, check } = hookRequest({
    method: "PUT", path: "/workflows/custom", body: input, status: 409,
    response: { error: { code: "steps_in_use", message: "In use", statuses: [{ status_key: "review", issue_count: 2 }] } },
  });
  const expectCache = cacheChanges();
  const error = await useUpdateWorkflowMutation(api, ws).mutateAsync({ id: "custom", input }).catch((reason: unknown) => reason);
  check();
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ code: "steps_in_use", status: 409, details: { statuses: [{ statusKey: "review", issueCount: 2 }] } });
  expectCache();
});

test("deletes a workflow, removes its detail and previews and invalidates its list", async () => {
  const { api, check } = hookRequest({ method: "DELETE", path: "/workflows/custom" });
  const expectCache = cacheChanges();
  await useDeleteWorkflowMutation(api, ws).mutateAsync("custom");
  check();
  expectCache({ removed: [keys.workflow, keys.preview, keys.otherPreview], invalidated: [keys.workflows] });
});

test("previews a project workflow and caches the result under the requested workflow only", async () => {
  const { api, check } = hookRequest({
    method: "GET", path: "/projects/project/workflow-preview?workflow_id=",
    response: { missing: [{ status_key: "review", issue_count: 2 }] },
  });
  const expectCache = cacheChanges();
  await client.fetchQuery({ ...projectWorkflowPreviewQueryOptions(api, ws, "project", null), staleTime: 0 });
  check();
  expectCache({ written: [keys.defaultPreview] });
  expect(client.getQueryData(keys.defaultPreview)).toEqual({ missing: [{ statusKey: "review", issueCount: 2 }] });
});

test("switches a project's workflow and refreshes its previews and affected issues", async () => {
  const response = { ...project, workflow_id: "default", uses_default: true };
  const { api, check } = hookRequest({
    method: "PUT", path: "/projects/project/workflow", body: { workflow_id: null, remap }, response,
  });
  const expectCache = cacheChanges();
  await useUpdateProjectWorkflowMutation(api, ws).mutateAsync({ id: "project", input: { workflowId: null, remap } });
  check();
  expectCache({ written: [keys.project], invalidated: [keys.projects, keys.preview, keys.defaultPreview, ...affectedIssues] });
  expect(client.getQueryData(keys.project)).toEqual(ProjectSchema.parse(response));
});
