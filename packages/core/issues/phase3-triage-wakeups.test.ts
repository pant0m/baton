// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  batchIssuesBody,
  CommentSchema,
  createApiClient,
  createIssueViewStore,
  createMemoryStorage,
  escapeQuotedMentions,
  formatConsolidatedAnnotations,
  IssueSchema,
  IssueViewLayoutSchema,
  SavedIssueViewSchema,
  WakeupSchema,
  workKeys,
} from "../index";

const wsId = "11111111-1111-4111-8111-111111111111";
const time = "2026-12-01T12:00:00Z";
const later = "2026-12-01T12:30:00Z";
const actor = { type: "member", id: "user-1" } as const;

const baseIssueWire = {
  id: "issue-1",
  number: 1,
  identifier: "ACM-1",
  title: "Phase 3 task",
  description: "",
  status_key: "todo",
  priority: "high",
  assignee: null,
  creator: actor,
  project_id: null,
  parent_id: null,
  start_date: "2026-12-01",
  due_date: "2026-12-05",
  position: 1,
  revision: 1,
  created_at: time,
  updated_at: time,
  sub_issue_count: 0,
  sub_issue_done_count: 0,
};

const baseWakeupWire = {
  id: "wk-1",
  workspace_id: wsId,
  issue_id: "issue-1",
  chat_id: null,
  agent_id: "agent-1",
  created_by_type: "member",
  created_by_id: "user-1",
  prompt: "Follow up on CI status",
  fire_at: later,
  status: "pending",
  fired_run_id: null,
  failure_reason: "",
  created_at: time,
  updated_at: time,
};

test("IssueSchema maps duplicate, unread, subscriber, and date fields with safe defaults", () => {
  const plain = IssueSchema.parse(baseIssueWire);
  expect(plain.startDate).toBe("2026-12-01");
  expect(plain.dueDate).toBe("2026-12-05");
  expect(plain.duplicateOfId).toBeNull();
  expect(plain.duplicateOfIdentifier).toBeNull();
  expect(plain.unread).toBe(false);
  expect(plain.subscribed).toBe(false);
  expect(plain.subscriberIds).toEqual([]);

  const populated = IssueSchema.parse({
    ...baseIssueWire,
    duplicate_of_id: "issue-0",
    duplicate_of_identifier: "ACM-0",
    unread: true,
    subscribed: true,
    subscriber_ids: ["user-1", "user-2"],
  });
  expect(populated).toMatchObject({
    duplicateOfId: "issue-0",
    duplicateOfIdentifier: "ACM-0",
    unread: true,
    subscribed: true,
    subscriberIds: ["user-1", "user-2"],
  });
});

test("IssueViewLayoutSchema and view store persist and restore gantt layout", () => {
  expect(IssueViewLayoutSchema.parse("gantt")).toBe("gantt");
  const saved = SavedIssueViewSchema.parse({
    id: "view-gantt",
    name: "Roadmap Gantt",
    project_id: null,
    layout: "gantt",
    filters: { status_keys: ["todo"], hidden_columns: ["cancelled"] },
    unavailable_filters: [],
    shared: true,
    owner: { id: "user-1", name: "Alice" },
    mine: true,
    created_at: time,
    updated_at: time,
  });
  expect(saved.layout).toBe("gantt");

  const storage = createMemoryStorage();
  const store1 = createIssueViewStore(storage, wsId, "user-1");
  store1.getState().setView("gantt");
  expect(store1.getState().view).toBe("gantt");

  const store2 = createIssueViewStore(storage, wsId, "user-1");
  expect(store2.getState().view).toBe("gantt");
});

test("CommentSchema maps resolved thread metadata and emoji reaction summaries", () => {
  const parsed = CommentSchema.parse({
    id: "c-1",
    issue_id: "issue-1",
    root_id: null,
    reply_to_id: null,
    author: { type: "agent", id: "agent-1" },
    body: "Draft proposal ready",
    is_note: false,
    mentions: [],
    revision: 2,
    deleted: false,
    created_at: time,
    updated_at: later,
    resolved_at: later,
    resolved_by: "user-1",
    reactions: [
      { emoji: "👍", count: 2, user_ids: ["user-1", "user-2"], reacted_by_me: true },
    ],
  });
  expect(parsed.resolvedAt).toBe(later);
  expect(parsed.resolvedBy).toBe("user-1");
  expect(parsed.reactions).toEqual([
    { emoji: "👍", count: 2, userIds: ["user-1", "user-2"], reactedByMe: true },
  ]);
});

test("escapeQuotedMentions neutralizes @ and mention:// spoofing inside consolidated annotations", () => {
  const spoofedQuote = "Check @Alice and [@Deploy Bot](mention://agent/bot-9) or mention://member/u-1";
  const escaped = escapeQuotedMentions(spoofedQuote);
  expect(escaped).not.toContain("mention://");
  expect(escaped).not.toMatch(/(?<!\\)@/u);

  const consolidated = formatConsolidatedAnnotations(
    [
      { quote: spoofedQuote, note: "Use staging credentials instead." },
      { quote: "Second paragraph\nwith newline", note: "Clarify retry backoff." },
    ],
    {
      mentionActor: { type: "agent", id: "agent-1", name: "Architect [Lead]" },
      summaryNote: "Please address both items:",
    },
  );

  expect(consolidated.startsWith("[@Architect \\[Lead\\]](mention://agent/agent-1) Please address both items:")).toBe(true);
  expect(consolidated).toContain("> Check \\@Alice and \\@Deploy Bot or mention\\://member/u-1");
  expect(consolidated).toContain("> Second paragraph\n> with newline");
  expect(consolidated).toContain("Clarify retry backoff.");
});

test("API client sends exact wire requests for batch, duplicate, subscribe, read, comment resolve/reactions, and wakeups", async () => {
  const calls: { url: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/issues/batch")) {
      return Response.json({
        updated_ids: ["issue-1"],
        deleted_ids: [],
        skipped: [{ id: "issue-2", identifier: "ACM-2", reason: "review_required" }],
      });
    }
    if (url.endsWith("/duplicate")) {
      return Response.json({ ...baseIssueWire, duplicate_of_id: "issue-9", duplicate_of_identifier: "ACM-9" });
    }
    if (url.endsWith("/subscribe")) {
      return Response.json({ subscribed: true, subscriber_ids: ["user-1"] });
    }
    if (url.endsWith("/read")) {
      return Response.json({ issue_id: "issue-1", last_read_at: later });
    }
    if (url.endsWith("/resolve")) {
      return Response.json({
        id: "c-1",
        issue_id: "issue-1",
        root_id: null,
        reply_to_id: null,
        author: actor,
        body: "Root",
        is_note: false,
        mentions: [],
        revision: 2,
        deleted: false,
        created_at: time,
        updated_at: later,
        resolved_at: later,
        resolved_by: "user-1",
        reactions: [],
      });
    }
    if (url.endsWith("/reactions")) {
      return Response.json({
        reactions: [{ emoji: "🚀", count: 1, user_ids: ["user-1"], reacted_by_me: true }],
      });
    }
    if (url.endsWith("/wakeups") && method === "GET") {
      return Response.json({ wakeups: [baseWakeupWire] });
    }
    if (url.endsWith("/wakeups") && method === "POST") {
      return Response.json({ wakeup: baseWakeupWire });
    }
    if (url.includes("/api/wakeups/") && method === "PATCH") {
      return Response.json({ ...baseWakeupWire, status: "cancelled" });
    }
    if (url.includes("/api/wakeups/") && method === "DELETE") {
      return Response.json({ deleted: true });
    }
    return Response.json({});
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => wsId });

  const batchRes = await api.batchIssues({
    issueIds: ["issue-1", "issue-2"],
    action: "update",
    statusKey: "done",
    addLabelIds: ["lbl-1"],
  });
  expect(batchRes).toEqual({
    updatedIds: ["issue-1"],
    deletedIds: [],
    // A server that predates skip codes sends neither field.
    skipped: [{ id: "issue-2", identifier: "ACM-2", reason: "review_required", code: "", field: "" }],
  });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/issues/batch",
    method: "POST",
    body: { issue_ids: ["issue-1", "issue-2"], action: "update", status_key: "done", add_label_ids: ["lbl-1"] },
  });

  const dupRes = await api.markIssueDuplicate("issue-1", "ACM-9");
  expect(dupRes.duplicateOfIdentifier).toBe("ACM-9");
  expect(calls.at(-1)?.body).toEqual({ duplicate_of: "ACM-9" });

  const subRes = await api.setIssueSubscribed("issue-1", true);
  expect(subRes).toEqual({ subscribed: true, subscriberIds: ["user-1"] });

  const readRes = await api.markIssueRead("issue-1");
  expect(readRes).toEqual({ issueId: "issue-1", lastReadAt: later });

  const resolvedComment = await api.resolveComment("issue-1", "c-1", true);
  expect(resolvedComment.resolvedAt).toBe(later);
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/issues/issue-1/comments/c-1/resolve",
    method: "PATCH",
    body: { resolved: true },
  });

  const reactionRes = await api.toggleCommentReaction("issue-1", "c-1", "🚀");
  expect(reactionRes.reactions[0]).toMatchObject({ emoji: "🚀", count: 1, reactedByMe: true });

  const wakeupsList = await api.listIssueWakeups("issue-1");
  expect(wakeupsList.wakeups).toHaveLength(1);
  expect(WakeupSchema.parse(baseWakeupWire).fireAt).toBe(later);

  const createdIssueWakeup = await api.createIssueWakeup("issue-1", { delayMinutes: 30, prompt: "Check PR" });
  expect(createdIssueWakeup.id).toBe("wk-1");
  expect(calls.at(-1)?.body).toEqual({ delay_minutes: 30, prompt: "Check PR" });

  await api.listChatWakeups("chat-1");
  await api.createChatWakeup("chat-1", { fireAt: later, prompt: "Ping chat" });
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/chats/chat-1/wakeups",
    method: "POST",
    body: { fire_at: later, prompt: "Ping chat" },
  });

  const cancelled = await api.updateWakeup("wk-1", { status: "cancelled" });
  expect(cancelled.status).toBe("cancelled");

  const deleted = await api.deleteWakeup("wk-1");
  expect(deleted.deleted).toBe(true);
});

test("applyRealtimeEvents invalidates caches for comment_reaction, wakeup, issue_subscriber, and issue_read events", () => {
  const client = new QueryClient();
  const parsedIssue = IssueSchema.parse(baseIssueWire);
  client.setQueryData(workKeys.issue(wsId, "issue-1"), parsedIssue);
  client.setQueryData(workKeys.comments(wsId, "issue-1"), { comments: [], truncated: false });
  client.setQueryData(workKeys.issueWakeups(wsId, "issue-1"), { wakeups: [] });
  client.setQueryData(workKeys.chatWakeups(wsId, "chat-1"), { wakeups: [] });
  client.setQueryData(workKeys.chat(wsId, "chat-1", { limit: 1 }), {});
  client.setQueryData(workKeys.chatsInfinite(wsId), { pages: [], pageParams: [] });
  client.setQueryData(workKeys.issues(wsId, {}), { pages: [{ issues: [parsedIssue], nextCursor: null }], pageParams: [null] });

  applyRealtimeEvents(client, wsId, [
    { type: "comment_reaction:changed", workspace_id: wsId, actor, payload: { issue_id: "issue-1" } },
    { type: "wakeup:changed", workspace_id: wsId, actor, payload: { issue_id: "issue-1", chat_id: "chat-1" } },
    { type: "issue_subscriber:changed", workspace_id: wsId, actor, payload: { issue_id: "issue-1" } },
    { type: "issue_read:changed", workspace_id: wsId, actor, payload: { issue_id: "issue-1" } },
  ]);

  expect(client.getQueryState(workKeys.comments(wsId, "issue-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issueWakeups(wsId, "issue-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.chatWakeups(wsId, "chat-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.chat(wsId, "chat-1", { limit: 1 }))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.chatsInfinite(wsId))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issue(wsId, "issue-1"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issues(wsId, {}))?.isInvalidated).toBe(true);
});

test("issue_read:changed patches unread in-place without invalidating general board/list caches", () => {
  const client = new QueryClient();
  const unreadIssue = IssueSchema.parse({ ...baseIssueWire, unread: true });
  const detailKey = workKeys.issue(wsId, "issue-1");
  const generalListKey = workKeys.issues(wsId, {});
  const unreadListKey = workKeys.issues(wsId, { readState: "unread" });
  client.setQueryData(detailKey, unreadIssue);
  client.setQueryData(generalListKey, { pages: [{ issues: [unreadIssue], nextCursor: null }], pageParams: [null] });
  client.setQueryData(unreadListKey, { pages: [{ issues: [unreadIssue], nextCursor: null }], pageParams: [null] });

  applyRealtimeEvents(client, wsId, [
    { type: "issue_read:changed", workspace_id: wsId, actor, payload: { issue_id: "issue-1" } },
  ]);

  expect(client.getQueryData<{ unread: boolean }>(detailKey)?.unread).toBe(false);
  expect(client.getQueryData<{ pages: { issues: { unread: boolean }[] }[] }>(generalListKey)?.pages[0]?.issues[0]?.unread).toBe(false);
  expect(client.getQueryState(detailKey)?.isInvalidated).toBe(false);
  expect(client.getQueryState(generalListKey)?.isInvalidated).toBe(false);
  expect(client.getQueryState(unreadListKey)?.isInvalidated).toBe(true);
});

test("batch bodies carry label removal, dates and parent changes", () => {
  expect(batchIssuesBody({
    issueIds: ["issue-1"], action: "update", removeLabelIds: ["lbl-1"], startDate: "2026-12-10", clearDueDate: true, parentId: "issue-9",
  })).toEqual({
    issue_ids: ["issue-1"], action: "update", remove_label_ids: ["lbl-1"], start_date: "2026-12-10", clear_due_date: true, parent_id: "issue-9",
  });
  expect(batchIssuesBody({ issueIds: ["issue-1"], action: "update", clearLabels: true, dueDate: "2026-12-20", clearStartDate: true, clearParent: true })).toEqual({
    issue_ids: ["issue-1"], action: "update", clear_labels: true, due_date: "2026-12-20", clear_start_date: true, clear_parent: true,
  });
});
