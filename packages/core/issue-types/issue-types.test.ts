// @vitest-environment node
import { MutationObserver, QueryClient, type QueryKey } from "@tanstack/react-query";
import { beforeEach, expect, test, vi } from "vitest";
import { createApiClient } from "../api/index";
import { applyRealtimeEvents } from "../realtime/sync";
import { workKeys } from "../workspace/work-keys";
import {
  IssueTypeFieldKindSchema,
  IssueTypeFieldSchema,
  IssueTypeListSchema,
  IssueTypeSchema,
  issueTypeBody,
  issueTypesQueryOptions,
  parseIssueTypeResponse,
  useCreateIssueTypeMutation,
  useDeleteIssueTypeMutation,
  useUpdateIssueTypeMutation,
} from "./index";

let queryClient: QueryClient;

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => queryClient,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(queryClient, options).mutate,
  }),
}));

const ws = "ws-1";
const now = "2026-12-01T10:00:00Z";

const wireType = {
  id: "type-bug",
  key: "bug",
  name: "Bug",
  color: "#ef4444",
  icon: "bug",
  description: "Product defect",
  default_assignee: { type: "agent", id: "agent-triage" },
  workflow_id: "wf-bug",
  acceptance_template: "- [ ] Reproduction test passes",
  fields: [
    { key: "severity", name: "Severity", kind: "select", required: true, placeholder: "Choose", options: ["sev1", "sev2"] },
    { key: "repro", name: "Repro steps", kind: "textarea" },
  ],
  is_builtin: true,
  position: 1,
  created_at: now,
  updated_at: now,
};

beforeEach(() => {
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
});

test("IssueTypeSchema, IssueTypeFieldSchema, and IssueTypeListSchema map wire fields and apply safe defaults", () => {
  expect(IssueTypeFieldKindSchema.parse("select")).toBe("select");
  expect(IssueTypeFieldKindSchema.parse("future_kind")).toBe("text");

  expect(IssueTypeFieldSchema.parse({
    key: "env",
    name: "Environment",
    kind: "unknown_kind",
  })).toEqual({
    key: "env",
    name: "Environment",
    kind: "text",
    required: false,
    placeholder: "",
    options: [],
  });

  const parsed = IssueTypeSchema.parse(wireType);
  expect(parsed).toEqual({
    id: "type-bug",
    key: "bug",
    name: "Bug",
    color: "#ef4444",
    icon: "bug",
    description: "Product defect",
    defaultAssignee: { type: "agent", id: "agent-triage" },
    workflowId: "wf-bug",
    acceptanceTemplate: "- [ ] Reproduction test passes",
    fields: [
      { key: "severity", name: "Severity", kind: "select", required: true, placeholder: "Choose", options: ["sev1", "sev2"] },
      { key: "repro", name: "Repro steps", kind: "textarea", required: false, placeholder: "", options: [] },
    ],
    isBuiltin: true,
    position: 1,
    createdAt: now,
    updatedAt: now,
  });

  expect(IssueTypeListSchema.parse({ issue_types: [wireType] })).toEqual({
    issueTypes: [parsed],
  });
  expect(IssueTypeListSchema.parse({ issue_types: null })).toEqual({ issueTypes: [] });
  expect(parseIssueTypeResponse({ issue_type: wireType })).toEqual(parsed);
  expect(parseIssueTypeResponse(wireType)).toEqual(parsed);

  const sparse = IssueTypeSchema.parse({
    id: "type-task",
    key: "task",
    name: "Task",
    created_at: now,
    updated_at: now,
  });
  expect(sparse).toEqual({
    id: "type-task",
    key: "task",
    name: "Task",
    color: "",
    icon: "",
    description: "",
    defaultAssignee: null,
    workflowId: null,
    acceptanceTemplate: "",
    fields: [],
    isBuiltin: false,
    position: 0,
    createdAt: now,
    updatedAt: now,
  });
});

test("issueTypeBody and API client methods send expected snake_case requests", async () => {
  expect(issueTypeBody({
    key: "incident",
    name: "Incident",
    color: "#f97316",
    icon: "flame",
    description: "Production incident",
    defaultAssignee: { type: "squad", id: "squad-oncall" },
    workflowId: "wf-incident",
    acceptanceTemplate: "Postmortem linked",
    fields: [{ key: "impact", name: "Impact", kind: "text", required: true }],
    position: 3,
  })).toEqual({
    key: "incident",
    name: "Incident",
    color: "#f97316",
    icon: "flame",
    description: "Production incident",
    default_assignee: { type: "squad", id: "squad-oncall" },
    workflow_id: "wf-incident",
    acceptance_template: "Postmortem linked",
    fields: [{ key: "impact", name: "Impact", kind: "text", required: true, placeholder: "", options: [] }],
    position: 3,
  });

  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ issue_types: [wireType] }))
    .mockResolvedValueOnce(Response.json(wireType, { status: 201 }))
    .mockResolvedValueOnce(Response.json({ ...wireType, name: "Defect" }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  const listed = await queryClient.fetchQuery(issueTypesQueryOptions(api, ws));
  expect(listed.issueTypes).toHaveLength(1);
  expect(fetch.mock.calls[0]?.[0]).toBe("https://baton.test/api/issue-types");

  const created = await api.createIssueType({ key: "bug", name: "Bug", color: "#ef4444" });
  expect(created.key).toBe("bug");
  expect(fetch.mock.calls[1]?.[0]).toBe("https://baton.test/api/issue-types");
  expect(fetch.mock.calls[1]?.[1]?.method).toBe("POST");
  expect(JSON.parse(String(fetch.mock.calls[1]?.[1]?.body))).toEqual({
    key: "bug",
    name: "Bug",
    color: "#ef4444",
  });

  const updated = await api.updateIssueType("type/bug", { name: "Defect", workflowId: null });
  expect(updated.name).toBe("Defect");
  expect(fetch.mock.calls[2]?.[0]).toBe("https://baton.test/api/issue-types/type%2Fbug");
  expect(fetch.mock.calls[2]?.[1]?.method).toBe("PATCH");
  expect(JSON.parse(String(fetch.mock.calls[2]?.[1]?.body))).toEqual({
    name: "Defect",
    workflow_id: null,
  });

  await expect(api.deleteIssueType("type/bug")).resolves.toBeUndefined();
  expect(fetch.mock.calls[3]?.[0]).toBe("https://baton.test/api/issue-types/type%2Fbug");
  expect(fetch.mock.calls[3]?.[1]?.method).toBe("DELETE");
});

test("issue-type mutations and realtime events invalidate issue-types and affected issue caches", async () => {
  const keys: QueryKey[] = [
    workKeys.issueTypes(ws),
    workKeys.issues(ws, {}),
    workKeys.issue(ws, "BAT-1"),
    workKeys.issueChildren(ws, "issue-1"),
    workKeys.issueTypes("ws-other"),
  ];
  const seed = () => {
    queryClient.clear();
    for (const key of keys) queryClient.setQueryData(key, "cached");
  };
  const invalidated = () => keys.filter((key) => queryClient.getQueryState(key)?.isInvalidated);

  seed();
  const createFetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json(wireType, { status: 201 }));
  const createApi = createApiClient({ baseUrl: "", fetch: createFetch });
  await useCreateIssueTypeMutation(createApi, ws).mutateAsync({ name: "Bug" });
  expect(invalidated()).toEqual([workKeys.issueTypes(ws)]);

  seed();
  const updateFetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json(wireType));
  const updateApi = createApiClient({ baseUrl: "", fetch: updateFetch });
  await useUpdateIssueTypeMutation(updateApi, ws).mutateAsync({ id: "type-bug", input: { name: "Defect" } });
  expect(invalidated()).toEqual(keys.slice(0, 4));

  seed();
  const deleteFetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(new Response(null, { status: 204 }));
  const deleteApi = createApiClient({ baseUrl: "", fetch: deleteFetch });
  await useDeleteIssueTypeMutation(deleteApi, ws).mutateAsync("type-bug");
  expect(invalidated()).toEqual(keys.slice(0, 4));

  seed();
  applyRealtimeEvents(queryClient, ws, [{ type: "issue_type:changed", workspace_id: ws, actor: null, payload: {} }]);
  expect(invalidated()).toEqual(keys.slice(0, 4));
});
