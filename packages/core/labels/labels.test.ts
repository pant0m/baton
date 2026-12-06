import { MutationObserver, QueryClient, type QueryKey } from "@tanstack/react-query";
import { beforeEach, expect, test, vi } from "vitest";
import { ApiError, createApiClient, type Me } from "../api/index";
import { authKeys } from "../auth/queries";
import { useUpdateWorkspaceMutation } from "../workspace/mutations";
import { applyRealtimeEvents } from "../realtime/sync";
import { workKeys } from "../workspace/work-keys";
import { useCreateLabelMutation, useDeleteLabelMutation, useUpdateLabelMutation } from "./mutations";
import { labelsQueryOptions } from "./queries";
import { LabelListSchema, LabelSchema } from "./schema";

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
const wire = { id: "bug", name: "Bug", color: "#ef4444", description: "Defects", created_at: time, updated_at: time };
const label = { id: "bug", name: "Bug", color: "#ef4444", description: "Defects", createdAt: time, updatedAt: time };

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
    workspace: new Headers(init?.headers).get("X-Workspace-ID"),
  };
}

test("label schema maps timestamps and defaults a missing description", () => {
  expect(LabelSchema.parse(wire)).toEqual(label);
  expect(LabelSchema.parse({ ...wire, description: undefined }).description).toBe("");
  expect(LabelListSchema.parse({ labels: [wire] })).toEqual({ labels: [label] });
});

test("label requests send workspace-scoped methods, paths and bodies", async () => {
  const list = client(() => Response.json({ labels: [wire] }));
  await expect(list.api.listLabels()).resolves.toEqual({ labels: [label] });
  expect(sent(list.fetch)).toEqual({ url: "https://baton.test/api/labels", method: "GET", body: undefined, workspace: ws });

  const create = client(() => Response.json(wire, { status: 201 }));
  await expect(create.api.createLabel({ name: "Bug", color: "#ef4444" })).resolves.toEqual(label);
  expect(sent(create.fetch)).toMatchObject({ url: "https://baton.test/api/labels", method: "POST", body: { name: "Bug", color: "#ef4444" } });

  const update = client(() => Response.json(wire));
  await update.api.updateLabel("a/b", { description: "" });
  expect(sent(update.fetch)).toMatchObject({ url: "https://baton.test/api/labels/a%2Fb", method: "PATCH", body: { description: "" } });

  const remove = client(() => new Response(null, { status: 204 }));
  await expect(remove.api.deleteLabel("bug")).resolves.toBeUndefined();
  expect(sent(remove.fetch)).toMatchObject({ url: "https://baton.test/api/labels/bug", method: "DELETE" });
});

test("duplicate label names surface the server code", async () => {
  const { api } = client(() => Response.json({ error: { code: "label_name_taken", message: "taken", field: "name" } }, { status: 409 }));
  const error = await api.createLabel({ name: "Bug", color: "#ef4444" }).catch((cause: unknown) => cause);
  expect(error).toBeInstanceOf(ApiError);
  expect(error).toMatchObject({ status: 409, code: "label_name_taken", field: "name" });
});

test("labels query uses the workspace label key", () => {
  const { api } = client(() => Response.json({ labels: [] }));
  expect(labelsQueryOptions(api, ws).queryKey).toEqual(workKeys.labels(ws));
});

function seed() {
  const keys: QueryKey[] = [
    workKeys.labels(ws),
    workKeys.issues(ws, { statusKey: "todo", sort: "position" }),
    workKeys.issue(ws, "ACM-1"),
    workKeys.issueChildren(ws, "id-1"),
    workKeys.statuses(ws),
    workKeys.labels("ws-2"),
  ];
  for (const key of keys) queryClient.setQueryData(key, "initial");
  return keys;
}

const invalidated = (keys: QueryKey[]) => keys.filter(key => queryClient.getQueryState(key)?.isInvalidated);

test("creating a label refreshes only the label list", async () => {
  const keys = seed();
  const { api } = client(() => Response.json(wire, { status: 201 }));
  await useCreateLabelMutation(api, ws).mutateAsync({ name: "Bug", color: "#ef4444" });
  expect(invalidated(keys)).toEqual([workKeys.labels(ws)]);
});

test("renaming or deleting a label also refreshes issue caches that embed it", async () => {
  let keys = seed();
  const update = client(() => Response.json(wire));
  await useUpdateLabelMutation(update.api, ws).mutateAsync({ id: "bug", input: { name: "Defect" } });
  expect(invalidated(keys)).toEqual(keys.slice(0, 4));

  queryClient.clear();
  keys = seed();
  const remove = client(() => new Response(null, { status: 204 }));
  await useDeleteLabelMutation(remove.api, ws).mutateAsync("bug");
  expect(invalidated(keys)).toEqual(keys.slice(0, 4));
});

test("renaming a workspace patches it in the me cache", async () => {
  const workspace = { id: ws, name: "Acme", slug: "acme", issuePrefix: "ACM", role: "owner" as const, agentIssueCompletion: "allowed" as const };
  const other = { ...workspace, id: "ws-2", name: "Other", slug: "other" };
  queryClient.setQueryData<Me>(authKeys.me, { user: { id: "u", email: "u@example.test", name: "U", aboutMe: "", avatar: "", interfaceLanguage: null, timezone: null }, workspaces: [workspace, other] });
  const { api, fetch } = client(() => Response.json({ id: ws, name: "Acme Labs", slug: "acme", issue_prefix: "ACM", role: "owner" }));

  await expect(useUpdateWorkspaceMutation(api).mutateAsync({ name: "Acme Labs" }))
    .resolves.toEqual({ ...workspace, name: "Acme Labs" });
  expect(sent(fetch)).toMatchObject({ url: "https://baton.test/api/workspace", method: "PATCH", body: { name: "Acme Labs" } });
  expect(queryClient.getQueryData<Me>(authKeys.me)?.workspaces).toEqual([{ ...workspace, name: "Acme Labs" }, other]);
  expect(queryClient.getQueryState(authKeys.me)?.isInvalidated).toBe(true);
});

const event = (type: string, payload: Record<string, unknown> = {}, workspace_id = ws) =>
  ({ type, workspace_id, actor: null, payload });

test("label:changed refreshes labels and every issue family in the matching workspace", () => {
  const keys = seed();
  applyRealtimeEvents(queryClient, ws, [event("label:changed", { id: "bug" }, "ws-2")]);
  expect(invalidated(keys)).toEqual([]);
  applyRealtimeEvents(queryClient, ws, [event("label:changed", { id: "bug" })]);
  expect(invalidated(keys)).toEqual(keys.slice(0, 4));
});

test("workspace:changed refreshes the me query", () => {
  queryClient.setQueryData(authKeys.me, "initial");
  queryClient.setQueryData(workKeys.labels(ws), "initial");
  applyRealtimeEvents(queryClient, ws, [event("workspace:changed", {}, "ws-2")]);
  expect(queryClient.getQueryState(authKeys.me)?.isInvalidated).toBe(false);
  applyRealtimeEvents(queryClient, ws, [event("workspace:changed", { id: ws })]);
  expect(queryClient.getQueryState(authKeys.me)?.isInvalidated).toBe(true);
  expect(queryClient.getQueryState(workKeys.labels(ws))?.isInvalidated).toBe(false);
});
