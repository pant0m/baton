// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  createApiClient,
  InboxArchiveAllResultSchema,
  InboxCountSchema,
  inboxCountQueryOptions,
  InboxItemSchema,
  InboxListSchema,
  inboxQueryOptions,
  refreshInbox,
  useArchiveAllInboxMutation,
  useArchiveInboxItemMutation,
  useMarkAllInboxReadMutation,
  useMarkInboxReadMutation,
  useMarkInboxUnreadMutation,
  useSnoozeInboxItemMutation,
  useUnarchiveInboxItemMutation,
  useUnsnoozeInboxItemMutation,
  workKeys,
} from "../index";

const now = "2026-11-30T16:00:00Z";
const snoozeAt = "2026-12-01T09:00:00Z";
const ws = "ws-1";

const wireItem = {
  id: "inb/1",
  workspace_id: ws,
  user_id: "user-1",
  issue_id: "issue-1",
  issue_identifier: "BAT-42",
  issue_title: "Ship inbox",
  kind: "comment_mention",
  title: "Mentioned you",
  body: "Please take a look",
  actor_type: "agent",
  actor_id: "agent-1",
  actor_name: "Reviewer",
  read_at: null,
  archived_at: null,
  snoozed_until: null,
  returned_at: null,
  created_at: now,
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("inbox schemas map snake_case fields and safe nullable defaults", () => {
  expect(InboxItemSchema.parse(wireItem)).toEqual({
    id: "inb/1",
    workspaceId: ws,
    userId: "user-1",
    issueId: "issue-1",
    issueIdentifier: "BAT-42",
    issueTitle: "Ship inbox",
    kind: "comment_mention",
    title: "Mentioned you",
    body: "Please take a look",
    actorType: "agent",
    actorId: "agent-1",
    actorName: "Reviewer",
    readAt: null,
    archivedAt: null,
    snoozedUntil: null,
    returnedAt: null,
    createdAt: now,
    itemsCount: 1,
    unread: true,
    snoozeArrivals: 0,
    issueStatusKey: "",
    assignedToMe: false,
  });

  // A row stands for the member's notifications on one issue.
  expect(InboxItemSchema.parse({
    ...wireItem, read_at: now, items_count: 4, unread: true, snooze_arrivals: 2, issue_status_key: "in_review", assigned_to_me: true,
  })).toMatchObject({ itemsCount: 4, unread: true, snoozeArrivals: 2, issueStatusKey: "in_review", assignedToMe: true });
  // Servers from before rows grouped by issue send one notification per row.
  expect(InboxItemSchema.parse({ ...wireItem, read_at: now })).toMatchObject({ itemsCount: 1, unread: false });

  expect(InboxItemSchema.parse({
    id: "inb-2",
    workspace_id: ws,
    user_id: "user-1",
    issue_id: null,
    kind: "system",
    actor_id: null,
    created_at: now,
  })).toMatchObject({
    issueId: null,
    issueIdentifier: "",
    issueTitle: "",
    title: "",
    body: "",
    actorType: "",
    actorId: "",
    actorName: "",
    readAt: null,
    archivedAt: null,
    snoozedUntil: null,
    returnedAt: null,
  });

  expect(InboxItemSchema.parse({ ...wireItem, subscribed: true })).toMatchObject({ subscribed: true });
  expect(InboxItemSchema.parse({ ...wireItem, subscribed: false })).not.toHaveProperty("subscribed");
  expect(InboxListSchema.parse({ items: null })).toEqual({ items: [], unreadCount: 0 });
  expect(InboxArchiveAllResultSchema.parse({})).toEqual({ archived: 0 });
  expect(InboxArchiveAllResultSchema.safeParse({ archived: -1 }).success).toBe(false);
  expect(InboxCountSchema.parse({ unread_count: 2 })).toEqual({ unreadCount: 2, nextSnoozeWakeAt: null });
  expect(InboxCountSchema.safeParse({ unread_count: 2, next_snooze_wake_at: "later" }).success).toBe(false);
  expect(InboxListSchema.parse({ items: [wireItem], unread_count: 3 })).toMatchObject({
    items: [{ id: "inb/1", issueIdentifier: "BAT-42" }],
    unreadCount: 3,
  });
});

test("inbox API client, query options, mutations, and refreshInbox wire routes and invalidate caches", async () => {
  const calls: Array<{ url: string; method: string; headers: Headers; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const headers = new Headers(init?.headers);
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, headers, body });

    if (url.endsWith("/api/inbox/count")) return Response.json({ unread_count: 1, next_snooze_wake_at: snoozeAt });
    if (url.endsWith("/api/inbox/archive-all")) return Response.json({ archived: 2 });
    if (url.includes("/api/inbox") && method === "GET") {
      return Response.json({ items: [wireItem], unread_count: 1 });
    }
    return new Response(null, { status: 204 });
  });

  const api = createApiClient({
    baseUrl: "https://baton.test",
    fetch,
    getWorkspaceId: () => ws,
    getCsrfToken: () => "csrf-1",
  });

  const inbox = await client.fetchQuery(inboxQueryOptions(api, ws, "snoozed"));
  expect(inbox.unreadCount).toBe(1);
  expect(calls.at(-1)?.url).toBe("https://baton.test/api/inbox?tab=snoozed");
  expect(calls.at(-1)?.headers.get("X-Workspace-ID")).toBe(ws);
  const count = await client.fetchQuery(inboxCountQueryOptions(api, ws));
  expect(count).toEqual({ unreadCount: 1, nextSnoozeWakeAt: snoozeAt });
  expect(calls.at(-1)?.headers.get("X-Workspace-ID")).toBe(ws);

  const seed = () => {
    client.setQueryData(workKeys.inboxCount(ws), count);
    client.setQueryData(workKeys.inboxCount("ws-other"), count);
    client.setQueryData(workKeys.inbox(ws, "inbox"), inbox);
    client.setQueryData(workKeys.inbox(ws, "snoozed"), inbox);
    client.setQueryData(workKeys.inbox("ws-other", "inbox"), inbox);
  };
  const assertInvalidated = () => {
    expect(client.getQueryState(workKeys.inboxCount(ws))?.isInvalidated).toBe(true);
    expect(client.getQueryState(workKeys.inboxCount("ws-other"))?.isInvalidated).toBe(false);
    expect(client.getQueryState(workKeys.inbox(ws, "inbox"))?.isInvalidated).toBe(true);
    expect(client.getQueryState(workKeys.inbox(ws, "snoozed"))?.isInvalidated).toBe(true);
    expect(client.getQueryState(workKeys.inbox("ws-other", "inbox"))?.isInvalidated).toBe(false);
  };

  seed();
  await useMarkInboxReadMutation(api, ws).mutateAsync("inb/1");
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/inbox/inb%2F1/read", method: "POST" });
  assertInvalidated();

  seed();
  await useMarkInboxUnreadMutation(api, ws).mutateAsync("inb/1");
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/inbox/inb%2F1/unread", method: "POST" });
  assertInvalidated();

  seed();
  await useMarkAllInboxReadMutation(api, ws).mutateAsync();
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/inbox/read-all", method: "POST" });
  assertInvalidated();

  seed();
  await useArchiveInboxItemMutation(api, ws).mutateAsync("inb/1");
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/inbox/inb%2F1/archive", method: "POST" });
  assertInvalidated();

  seed();
  await useUnarchiveInboxItemMutation(api, ws).mutateAsync("inb/1");
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/inbox/inb%2F1/unarchive", method: "POST" });
  assertInvalidated();

  seed();
  await useSnoozeInboxItemMutation(api, ws).mutateAsync({ id: "inb/1", snoozedUntil: snoozeAt });
  expect(calls.at(-1)).toMatchObject({
    url: "https://baton.test/api/inbox/inb%2F1/snooze",
    method: "POST",
    body: { until: snoozeAt },
  });
  assertInvalidated();

  seed();
  await useUnsnoozeInboxItemMutation(api, ws).mutateAsync("inb/1");
  expect(calls.at(-1)).toMatchObject({ url: "https://baton.test/api/inbox/inb%2F1/unsnooze", method: "POST" });
  assertInvalidated();

  seed();
  await expect(useArchiveAllInboxMutation(api, ws).mutateAsync({ tab: "snoozed", ids: ["inb/1", "inb-2"] })).resolves.toEqual({ archived: 2 });
  expect(calls.at(-1)).toMatchObject({
    url: "https://baton.test/api/inbox/archive-all",
    method: "POST",
    body: { tab: "snoozed", ids: ["inb/1", "inb-2"] },
  });
  assertInvalidated();

  seed();
  await refreshInbox(client, ws);
  assertInvalidated();
});
