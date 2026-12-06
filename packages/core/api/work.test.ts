// @vitest-environment node
import { expect, expectTypeOf, test, vi } from "vitest";
import {
  ApiError, createApiClient, IssueSchema, ProjectResourceSchema, ProjectSchema, StatusSchema,
  WorkflowSchema, type AddProjectResourceInput, type ApiClient, type UpdateProjectResourceInput,
  type UpdateWorkflowInput, type WorkflowStepInput,
} from "../index";

const time = "2026-11-27T01:23:45Z";
const user = { type: "member", id: "user" } as const;
const status = { key: "review", name: "Review", category: "started", color: "#abcdef", position: 2, is_builtin: false };
const step = { status_key: "review", handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: "todo" };
const workflow = {
  id: "workflow", name: "Default", description: "", is_default: true, created_by: null, created_at: time,
  updated_at: time, steps: [{ ...step, position: 0, effective_next_status_key: "done" }],
};
const project = {
  id: "project", name: "Baton", icon: "", description: "", status: "in_progress", priority: "none",
  lead: user, start_date: "2026-11-27", target_date: null, workflow_id: "workflow",
  creator: user, created_at: time, updated_at: time, progress: { done: 1, total: 2, cancelled: 0, percent: 50 },
};
const resource = {
  id: "resource", project_id: "project", label: "Source", position: 0, created_by: "user",
  created_at: time, updated_at: time, kind: "repository", ref: { url: "git@example.test:org/repo", git_ref: "main" },
};
const localResource = {
  ...resource, kind: "local_directory", ref: { machine_id: "mac", path: "/src", mode: "worktree" },
};
const issue = {
  id: "issue", number: 12, identifier: "ACM-12", title: "Issue", description: "", status_key: "review",
  priority: "high", assignee: user, creator: user, project_id: "project", parent_id: "parent",
  start_date: null, due_date: "2026-12-01", position: 1024.5, revision: 3, created_at: time,
  updated_at: time, sub_issue_count: 2, sub_issue_done_count: 1,
};

test("status schema maps fields and handles unfamiliar categories", () => {
  expect(StatusSchema.parse({ ...status, category: "future" })).toEqual({
    key: "review", name: "Review", category: "unknown", color: "#abcdef", position: 2, isBuiltin: false,
  });
});

test("workflow schema preserves library order and maps handler and step fields", () => {
  const second = { ...workflow.steps[0], status_key: "backlog", handler: { type: "future", id: "actor" } };
  expect(WorkflowSchema.parse({ ...workflow, steps: [...workflow.steps, second] })).toEqual({
    id: "workflow", name: "Default", description: "", isDefault: true, createdBy: null, createdAt: time,
    updatedAt: time, steps: [
      { statusKey: "review", handler: { type: "none", id: null }, instructions: "", position: 0,
        nextStatusKey: null, backStatusKey: "todo", effectiveNextStatusKey: "done" },
      { statusKey: "backlog", handler: { type: "unknown", id: "actor", wireType: "future" }, instructions: "", position: 0,
        nextStatusKey: null, backStatusKey: "todo", effectiveNextStatusKey: "done" },
    ],
  });
});

test("project schema maps fields and handles unfamiliar status, priority and lead", () => {
  expect(ProjectSchema.parse({
    ...project, status: "future", priority: "future", lead: { type: "future", id: "lead" }, future_field: true,
  })).toEqual({
    id: "project", name: "Baton", icon: "", description: "", status: "unknown", priority: "unknown",
    lead: { type: "unknown", id: "lead" }, startDate: "2026-11-27", targetDate: null, workflowId: "workflow",
    folderId: null, visibility: "workspace", memberCount: 0, creator: user, createdAt: time, updatedAt: time,
    archivedAt: null, archivedBy: null, progress: project.progress,
  });
});

test("resource schema narrows its ref by kind and maps fields", () => {
  const common = { id: "resource", projectId: "project", label: "Source", position: 0, createdBy: "user", createdAt: time, updatedAt: time };
  expect(ProjectResourceSchema.parse(resource)).toEqual({
    ...common, kind: "repository", ref: { url: resource.ref.url, gitRef: "main", autoPr: false },
  });
  expect(ProjectResourceSchema.parse(localResource)).toEqual({
    ...common, kind: "local_directory", ref: { machineId: "mac", path: "/src", mode: "worktree", autoPr: false },
  });
  expect(ProjectResourceSchema.parse({ ...resource, ref: { url: resource.ref.url } }).ref).toEqual({
    url: resource.ref.url, gitRef: null, autoPr: false,
  });
  expect(ProjectResourceSchema.parse({
    ...resource, ref: { url: resource.ref.url, git_ref: "main", auto_pr: true, base_branch: "main" },
  }).ref).toEqual({ url: resource.ref.url, gitRef: "main", autoPr: true, baseBranch: "main" });
  expect(ProjectResourceSchema.parse({
    ...localResource, ref: { ...localResource.ref, auto_pr: true, base_branch: "develop" },
  }).ref).toEqual({ machineId: "mac", path: "/src", mode: "worktree", autoPr: true, baseBranch: "develop" });
  expect(ProjectResourceSchema.parse({
    ...localResource, ref: { machine_id: "mac", path: "/src", mode: "docker_worktree", docker_image: "node:22", auto_pr: true },
  }).ref).toEqual({ machineId: "mac", path: "/src", mode: "docker_worktree", dockerImage: "node:22", autoPr: true });
  expect(ProjectResourceSchema.parse({
    ...resource,
    verification_policy: {
      checks: [{ name: "lint", command: "pnpm lint", timeout_seconds: 120, when: "pre_complete" }],
      max_repair_attempts: 2,
      block_on_failure: true,
    },
  }).verificationPolicy).toEqual({
    checks: [{ name: "lint", command: "pnpm lint", timeoutSeconds: 120, when: "pre_complete" }],
    maxRepairAttempts: 2,
    blockOnFailure: true,
  });
});

test("resource lists preserve unknown kinds and modes and normalize missing repository refs", async () => {
  const opaque = { run_policy: { retries: 2 }, path: "/src" };
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({
    resources: [
      { ...resource, id: "future", kind: "artifact", ref: opaque },
      { ...localResource, id: "new-mode", ref: { ...localResource.ref, mode: "future" } },
      { ...resource, id: "null-ref", ref: { url: resource.ref.url, git_ref: null } },
      { ...resource, id: "missing-ref", ref: { url: resource.ref.url } },
      { ...resource, id: "malformed", ref: null },
      resource,
    ],
  }, { headers: { "X-Baton-Truncated": "true" } }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const { resources, truncated } = await api.listProjectResources("project");
  expect(truncated).toBe(true);
  expect(resources.map(({ id, kind, ref }) => ({ id, kind, ref }))).toEqual([
    { id: "future", kind: "unknown", ref: opaque },
    { id: "new-mode", kind: "local_directory", ref: { machineId: "mac", path: "/src", mode: "unknown", autoPr: false } },
    { id: "null-ref", kind: "repository", ref: { url: resource.ref.url, gitRef: null, autoPr: false } },
    { id: "missing-ref", kind: "repository", ref: { url: resource.ref.url, gitRef: null, autoPr: false } },
    { id: "resource", kind: "repository", ref: { url: resource.ref.url, gitRef: "main", autoPr: false } },
  ]);
});

test("resource write inputs exclude unknown kinds and modes", () => {
  expectTypeOf<AddProjectResourceInput["kind"]>().toEqualTypeOf<"repository" | "local_directory">();
  type DirectoryAdd = Extract<AddProjectResourceInput, { kind: "local_directory" }>;
  expectTypeOf<DirectoryAdd["ref"]["mode"]>().toEqualTypeOf<"in_place" | "worktree" | "docker_worktree" | undefined>();
  expectTypeOf<NonNullable<UpdateProjectResourceInput["ref"]>["mode"]>()
    .toEqualTypeOf<"in_place" | "worktree" | "docker_worktree" | undefined>();
});

test("workflow replacement requires name, description and steps while remap remains optional", () => {
  expectTypeOf<Pick<UpdateWorkflowInput, "name" | "description" | "steps">>()
    .toEqualTypeOf<{ name: string; description: string; steps: readonly WorkflowStepInput[] }>();
  expectTypeOf<{ name: string; description: string; steps: [] }>().toExtend<UpdateWorkflowInput>();
});

test.each([
  ["true", true], ["false", false], [undefined, false],
] as const)("listChildren exposes the truncation header value %s", async (header, truncated) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({ issues: [issue] }, {
    headers: header === undefined ? {} : { "X-Baton-Truncated": header },
  }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  await expect(api.listChildren(issue.id)).resolves.toEqual({ issues: [IssueSchema.parse(issue)], truncated });
});

test("issue schema maps fields and handles unfamiliar priority and actor types", () => {
  expect(IssueSchema.parse({ ...issue, priority: "future", assignee: { type: "future", id: "user" } })).toEqual({
    id: "issue", number: 12, identifier: "ACM-12", title: "Issue", description: "", statusKey: "review",
    priority: "unknown", assignee: { type: "unknown", id: "user" }, creator: user, projectId: "project",
    parentId: "parent", startDate: null, dueDate: "2026-12-01", position: 1024.5, revision: 3, titleRevision: 3, descriptionRevision: 3,
    createdAt: time, updatedAt: time, subIssueCount: 2, subIssueDoneCount: 1, labels: [],
    waitingCount: 0, hasCancelledBlocker: false, startDeferred: false, selfCompleted: false,
    duplicateOfId: null, duplicateOfIdentifier: null, unread: false, subscribed: false, subscriberIds: [], propertyValues: {},
  });
});

test("issue schema keeps label summaries and defaults them to an empty list", () => {
  const labels = [{ id: "bug", name: "Bug", color: "#ef4444" }];
  expect(IssueSchema.parse({ ...issue, labels }).labels).toEqual(labels);
  expect(IssueSchema.parse(issue).labels).toEqual([]);
});

test("issue schema maps optional issue_type_key, custom_fields and owner_id without altering plain issues", () => {
  const typed = IssueSchema.parse({
    ...issue,
    issue_type_key: "bug",
    custom_fields: { severity: "sev1" },
    owner_id: "user",
  });
  expect(typed).toMatchObject({
    issueTypeKey: "bug",
    customFields: { severity: "sev1" },
    ownerId: "user",
  });
  const emptyExtras = IssueSchema.parse({ ...issue, custom_fields: {}, owner_id: null });
  expect(emptyExtras).not.toHaveProperty("issueTypeKey");
  expect(emptyExtras).not.toHaveProperty("customFields");
  expect(emptyExtras).not.toHaveProperty("ownerId");
});

const workflowInput = {
  name: "Delivery", description: "", steps: [
    { statusKey: "review", handler: { type: "none", id: null } as const, instructions: "", nextStatusKey: null, backStatusKey: "todo" },
  ],
};
const workflowBody = { name: "Delivery", description: "", steps: [step] };
const remap = { review: "todo" };

const requests: [string, (api: ApiClient) => Promise<unknown>, string, string, unknown, unknown][] = [
  ["listStatuses", api => api.listStatuses(), "GET", "/statuses", undefined, { statuses: [status] }],
  ["createStatus", api => api.createStatus({ name: "Review", category: "started", color: "#abcdef" }),
    "POST", "/statuses", { name: "Review", category: "started", color: "#abcdef" }, status],
  ["updateStatus", api => api.updateStatus("review/a", { color: "#abcdef" }),
    "PATCH", "/statuses/review%2Fa", { color: "#abcdef" }, status],
  ["reorderStatuses", api => api.reorderStatuses({ category: "started", keys: ["review"] }),
    "PUT", "/statuses/order", { category: "started", keys: ["review"] }, undefined],
  ["archiveStatus", api => api.archiveStatus("review"), "DELETE", "/statuses/review", undefined, undefined],
  ["listWorkflows", api => api.listWorkflows(), "GET", "/workflows", undefined, { workflows: [workflow] }],
  ["getWorkflow", api => api.getWorkflow("workflow"), "GET", "/workflows/workflow", undefined, workflow],
  ["createWorkflow", api => api.createWorkflow(workflowInput), "POST", "/workflows", workflowBody, workflow],
  ["updateWorkflow", api => api.updateWorkflow("workflow", workflowInput),
    "PUT", "/workflows/workflow", workflowBody, workflow],
  ["updateWorkflow with remap", api => api.updateWorkflow("workflow", { ...workflowInput, remap }),
    "PUT", "/workflows/workflow", { ...workflowBody, remap }, workflow],
  ["deleteWorkflow", api => api.deleteWorkflow("workflow"), "DELETE", "/workflows/workflow", undefined, undefined],
  ["setDefaultWorkflow", api => api.setDefaultWorkflow("workflow/1"), "POST", "/workflows/workflow%2F1/default", undefined, workflow],
  ["listProjects", api => api.listProjects(), "GET", "/projects", undefined, { projects: [project] }],
  ["getProject", api => api.getProject("project"), "GET", "/projects/project", undefined, project],
  ["createProject", api => api.createProject({ name: "Baton", icon: "B", description: "Project", status: "planned",
    priority: "high", lead: user, startDate: "2026-11-27", targetDate: "2026-12-01" }),
    "POST", "/projects", { name: "Baton", icon: "B", description: "Project", status: "planned",
      priority: "high", lead: user, start_date: "2026-11-27", target_date: "2026-12-01" }, project],
  ["createProject with workflowId", api => api.createProject({ name: "Baton", workflowId: "workflow" }),
    "POST", "/projects", { name: "Baton", workflow_id: "workflow" }, project],
  ["createProject with null workflowId", api => api.createProject({ name: "Baton", workflowId: null }),
    "POST", "/projects", { name: "Baton", workflow_id: null }, project],
  ["updateProject", api => api.updateProject("project", { lead: null, startDate: null, targetDate: null }),
    "PATCH", "/projects/project", { lead: null, start_date: null, target_date: null }, project],
  ["archiveProject", api => api.archiveProject("project"), "POST", "/projects/project/archive", undefined, { ...project, archived_at: time, archived_by: "user", paused_autopilot_ids: ["ap-1"] }],
  ["restoreProject", api => api.restoreProject("project"), "POST", "/projects/project/restore", undefined, project],
  ["getProjectSubscription", api => api.getProjectSubscription("project"), "GET", "/projects/project/subscription", undefined, { subscribed: true, subscriber_count: 2 }],
  ["subscribeProject", api => api.subscribeProject("project"), "PUT", "/projects/project/subscription", undefined, { subscribed: true, subscriber_count: 2 }],
  ["unsubscribeProject", api => api.unsubscribeProject("project"), "DELETE", "/projects/project/subscription", undefined, { subscribed: false, subscriber_count: 1 }],
  ["deleteProject", api => api.deleteProject("project"), "DELETE", "/projects/project", undefined, undefined],
  ["previewProjectWorkflow", api => api.previewProjectWorkflow("project", "workflow"),
    "GET", "/projects/project/workflow-preview?workflow_id=workflow", undefined, { missing: [{ status_key: "review", issue_count: 2 }] }],
  ["previewProjectWorkflow for Default", api => api.previewProjectWorkflow("project", null),
    "GET", "/projects/project/workflow-preview?workflow_id=", undefined, { missing: [] }],
  ["updateProjectWorkflow", api => api.updateProjectWorkflow("project", { workflowId: null, remap }),
    "PUT", "/projects/project/workflow", { workflow_id: null, remap }, project],
  ["listProjectResources", api => api.listProjectResources("project"),
    "GET", "/projects/project/resources", undefined, { resources: [resource, localResource] }],
  ["addProjectResource repository", api => api.addProjectResource("project", { kind: "repository", label: "Source",
    ref: { url: resource.ref.url, gitRef: "main" } }),
    "POST", "/projects/project/resources", { kind: "repository", label: "Source", ref: resource.ref }, resource],
  ["addProjectResource local", api => api.addProjectResource("project", { kind: "local_directory",
    ref: { machineId: "mac", path: "/src", mode: "worktree" } }),
    "POST", "/projects/project/resources", { kind: "local_directory", ref: localResource.ref }, localResource],
  ["addProjectResource repository with Baton Ship", api => api.addProjectResource("project", { kind: "repository",
    ref: { url: resource.ref.url, gitRef: "main", autoPr: true, baseBranch: "main" } }),
    "POST", "/projects/project/resources", { kind: "repository",
      ref: { url: resource.ref.url, git_ref: "main", auto_pr: true, base_branch: "main" } }, resource],
  ["updateProjectResource", api => api.updateProjectResource("project", "resource", { ref: { gitRef: "" }, position: 0, label: "" }),
    "PATCH", "/projects/project/resources/resource", { ref: { git_ref: "" }, position: 0, label: "" }, resource],
  ["updateProjectResource Baton Ship", api => api.updateProjectResource("project", "resource",
    { ref: { autoPr: true, baseBranch: "release" } }),
    "PATCH", "/projects/project/resources/resource", { ref: { auto_pr: true, base_branch: "release" } }, resource],
  ["addProjectResource docker_worktree", api => api.addProjectResource("project", { kind: "local_directory",
    ref: { machineId: "mac", path: "/src", mode: "docker_worktree", dockerImage: "ubuntu:24.04", autoPr: true } }),
    "POST", "/projects/project/resources", { kind: "local_directory",
      ref: { machine_id: "mac", path: "/src", mode: "docker_worktree", docker_image: "ubuntu:24.04", auto_pr: true } }, localResource],
  ["updateProjectResource docker_worktree", api => api.updateProjectResource("project", "resource",
    { ref: { mode: "docker_worktree", dockerImage: "node:22" } }),
    "PATCH", "/projects/project/resources/resource", { ref: { mode: "docker_worktree", docker_image: "node:22" } }, localResource],
  ["addProjectResource with verificationPolicy", api => api.addProjectResource("project", {
    kind: "repository",
    ref: { url: resource.ref.url, gitRef: "main" },
    verificationPolicy: {
      checks: [{ name: "test", command: "pnpm test", timeoutSeconds: 300, when: "pre_complete" }],
      maxRepairAttempts: 2,
      blockOnFailure: true,
    },
  }), "POST", "/projects/project/resources", {
    kind: "repository",
    ref: resource.ref,
    verification_policy: {
      checks: [{ name: "test", command: "pnpm test", timeout_seconds: 300, when: "pre_complete" }],
      max_repair_attempts: 2,
      block_on_failure: true,
    },
  }, resource],
  ["updateProjectResource clears verificationPolicy", api => api.updateProjectResource("project", "resource", {
    verificationPolicy: null,
  }), "PATCH", "/projects/project/resources/resource", { verification_policy: null }, resource],
  ["removeProjectResource", api => api.removeProjectResource("project", "resource"),
    "DELETE", "/projects/project/resources/resource", undefined, undefined],
  ["listIssues", api => api.listIssues({ projectId: "none", statusKey: ["todo", "review", "todo"], assignee: "member:123",
    priority: "high", parentId: "parent", q: "a & b", sort: "number", order: "desc", limit: 200, cursor: "a+/=" }),
    "GET", "/issues?project_id=none&status_key=review&status_key=todo&assignee=member%3A123&priority=high&parent_id=parent&q=a+%26+b&sort=number&order=desc&limit=200&cursor=a%2B%2F%3D",
    undefined, { issues: [issue], next_cursor: "next" }],
  ["listIssues by label, type and creator", api => api.listIssues({ labelId: "bug", typeKey: "incident", creator: "member:alice", sort: "updated", order: "desc" }),
    "GET", "/issues?label_id=bug&type_key=incident&creator=member%3Aalice&sort=updated&order=desc", undefined, { issues: [], next_cursor: null }],
  ["listIssues without filters", api => api.listIssues(), "GET", "/issues", undefined, { issues: [], next_cursor: null }],
  ["listIssues without assignee", api => api.listIssues({ statusKey: "review", assignee: "none", sort: "position", limit: 50 }),
    "GET", "/issues?status_key=review&assignee=none", undefined, { issues: [], next_cursor: null }],
  ["getIssue", api => api.getIssue("ACM-12"), "GET", "/issues/ACM-12", undefined, issue],
  ["createIssue with omitted assignee and project", api => api.createIssue({ title: "Issue", parentId: "parent" }),
    "POST", "/issues", { title: "Issue", parent_id: "parent" }, issue],
  ["createIssue with explicit nulls", api => api.createIssue({ title: "Issue", assignee: null, projectId: null }),
    "POST", "/issues", { title: "Issue", assignee: null, project_id: null }, issue],
  ["createIssue with choices", api => api.createIssue({ title: "Issue", description: "Details", statusKey: "todo",
    assignee: user, projectId: "project", priority: "urgent", startDate: "2026-11-27", dueDate: "2026-12-01" }),
    "POST", "/issues", { title: "Issue", description: "Details", status_key: "todo", assignee: user,
      project_id: "project", priority: "urgent", start_date: "2026-11-27", due_date: "2026-12-01" }, issue],
  ["createIssue with labels", api => api.createIssue({ title: "Issue", labelIds: ["bug", "ui"] }),
    "POST", "/issues", { title: "Issue", label_ids: ["bug", "ui"] }, issue],
  ["createIssue with issueTypeKey, customFields and ownerId", api => api.createIssue({
    title: "Bug", issueTypeKey: "bug", customFields: { severity: "sev1" }, ownerId: "user",
  }), "POST", "/issues", {
    title: "Bug", issue_type_key: "bug", custom_fields: { severity: "sev1" }, owner_id: "user",
  }, issue],
  ["updateIssue replaces labels", api => api.updateIssue("issue", { labelIds: [] }),
    "PATCH", "/issues/issue", { label_ids: [] }, issue],
  ["updateIssue clears nullable fields", api => api.updateIssue("issue", { startDate: null, dueDate: null,
    assignee: null, projectId: null, parentId: null }),
    "PATCH", "/issues/issue", { start_date: null, due_date: null, assignee: null, project_id: null, parent_id: null }, issue],
  ["updateIssue text includes revision", api => api.updateIssue("ACM-12", { title: "Updated", description: "", revision: 3 }),
    "PATCH", "/issues/ACM-12", { title: "Updated", description: "", revision: 3 }, issue],
  ["updateIssue drops a revision on a non-text patch", api => api.updateIssue("issue", { statusKey: "todo", revision: 3 }),
    "PATCH", "/issues/issue", { status_key: "todo" }, issue],
  ["deleteIssue", api => api.deleteIssue("ACM-12"), "DELETE", "/issues/ACM-12", undefined, undefined],
  ["moveIssue", api => api.moveIssue("ACM-12", { statusKey: "review", beforeId: "above", afterId: null }),
    "POST", "/issues/ACM-12/move", { status_key: "review", before_id: "above", after_id: null }, { ...issue, rebalanced: true }],
  ["listChildren", api => api.listChildren("ACM-12"), "GET", "/issues/ACM-12/children", undefined, { issues: [issue] }],
];

test.each(requests)("%s sends the expected method, URL and body", async (_name, run, method, path, body, result) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(
    result === undefined ? new Response(null, { status: 204 }) : Response.json(result),
  );
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  await run(api);
  expect(fetch).toHaveBeenCalledExactlyOnceWith(`https://baton.test/api${path}`, expect.objectContaining({
    method, body: body === undefined ? undefined : expect.any(String),
  }));
  if (body !== undefined) expect(JSON.parse(String(fetch.mock.calls[0]?.[1]?.body))).toEqual(body);
});

test("list, workflow preview and move return camelCase response data", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ issues: [issue], next_cursor: "next" }))
    .mockResolvedValueOnce(Response.json({ missing: [{ status_key: "review", issue_count: 2 }] }))
    .mockResolvedValueOnce(Response.json({ ...issue, rebalanced: true }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const parsed = IssueSchema.parse(issue);
  await expect(api.listIssues()).resolves.toEqual({ issues: [parsed], nextCursor: "next" });
  await expect(api.previewProjectWorkflow("project", "workflow")).resolves.toEqual({ missing: [{ statusKey: "review", issueCount: 2 }] });
  await expect(api.moveIssue("issue", { statusKey: "review", beforeId: null, afterId: null }))
    .resolves.toEqual({ ...parsed, rebalanced: true });
});

test.each([
  ["stale_revision", { current: { title: "Latest", description: "Text", revision: 4, extra: true } },
    { current: { title: "Latest", description: "Text", revision: 4 } }],
  ["steps_in_use", { statuses: [{ status_key: "review", issue_count: 2 }] },
    { statuses: [{ statusKey: "review", issueCount: 2 }] }],
  ["stale_revision", { current: { title: "Incomplete" } }, undefined],
  ["status_in_use", { details: { issue_count: 2, workflows: [{ id: "wf", name: "Release" }] } },
    { issue_count: 2, workflows: [{ id: "wf", name: "Release", is_default: false }] }],
  ["status_in_use", { details: { issue_count: -1, workflows: "invalid" } }, undefined],
  ["steps_in_use", { statuses: "invalid" }, undefined],
  ["validation", { field: "status_key", arbitrary: true }, undefined],
  ...["forbidden", "not_found", "not_supported_yet", "builtin_status", "status_in_use", "default_workflow",
    "workflow_in_use", "duplicate_resource", "status_not_in_workflow", "stale_neighbours", "parent_cycle"]
    .map(code => [code, { current: { title: "Latest", description: "Text", revision: 4 } }, undefined] as const),
] as const)("preserves %s and only exposes valid recognized details", async (code, extra, details) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({
    error: { code, message: "Server message", ...extra },
  }, { status: 409 }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  const error = await api.getIssue("issue").catch((reason: unknown) => reason);
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ code, status: 409, message: "Server message", details,
    field: "field" in extra ? extra.field : undefined });
});

test("project list accepts lean rows, strips descriptions, and reads truncation", async () => {
  const { description, ...item } = project;
  const api = createApiClient({ baseUrl: "https://baton.test", fetch: async input =>
    String(input).endsWith("/projects") ? Response.json({ projects: [item, project] }, {
      headers: { "X-Baton-Truncated": "true" },
    }) : Response.json(project),
  });
  const result = await api.listProjects();
  expectTypeOf<"description">().not.toExtend<keyof typeof result.projects[number]>();
  expect(result.truncated).toBe(true);
  expect(result.projects).toHaveLength(2);
  for (const row of result.projects) expect(row).not.toHaveProperty("description");
  expect((await api.getProject(project.id)).description).toBe(description);
});

test("createIssue can target a workspace other than the current one", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json(issue));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "current" });
  await api.createIssue({ title: "Issue" }, { workspaceId: "created" });
  expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-Workspace-ID")).toBe("created");
});

test("moveIssue can target a workspace other than the current one", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({ ...issue, rebalanced: false }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "current" });
  await api.moveIssue("ACM-12", { statusKey: "todo", beforeId: "ACM-11", afterId: null }, { workspaceId: "created" });
  expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-Workspace-ID")).toBe("created");
});
