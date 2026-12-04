import { QueryClient, QueryObserver, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  chatRunEventsQueryOptions,
  createApiClient,
  workKeys,
  type ApiClient,
  type RealtimeEvent,
} from "../index";

const ws = "ws-1";
const otherWs = "ws-2";
const squadId = "squad-1";
const chatId = "chat-1";
const runId = "run-1";
const issueId = "issue-1";

const event = (type: string, payload: Record<string, unknown>, workspace_id = ws): RealtimeEvent => ({
  type,
  workspace_id,
  actor: null,
  payload,
});

let client: QueryClient;

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
});
afterEach(() => client.clear());

test("squad:changed invalidates squad caches only in the matching workspace", () => {
  const active = workKeys.squads(ws, false);
  const archived = workKeys.squads(ws, true);
  const detail = workKeys.squad(ws, squadId);
  const otherDetail = workKeys.squad(ws, "other");
  const otherWsKey = workKeys.squads(otherWs);
  const keys: QueryKey[] = [active, archived, detail, otherDetail, otherWsKey];

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [
    event("squad:changed", { id: squadId }, otherWs),
    event("squad:changed", { id: squadId }),
  ]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([active, archived, detail]);

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("squad:changed", {})]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([active, archived, detail, otherDetail]);
});

test("run_input:changed invalidates issue and chat run input caches appropriately", () => {
  const inputs = workKeys.runInputs(ws, runId);
  const otherInputs = workKeys.runInputs(ws, "other-run");
  const runDetail = workKeys.run(ws, runId);
  const issueRuns = workKeys.issueRuns(ws, issueId);
  const comments = workKeys.comments(ws, issueId);
  const otherComments = workKeys.comments(otherWs, issueId);
  const chatDetail = workKeys.chat(ws, chatId);
  const chatPaged = workKeys.chat(ws, chatId, { beforeTurnSeq: 4 });
  const otherChat = workKeys.chat(ws, "other-chat");
  const keys: QueryKey[] = [inputs, otherInputs, runDetail, issueRuns, comments, otherComments, chatDetail, chatPaged, otherChat];

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("run_input:changed", { id: "inp-1", run_id: runId, issue_id: issueId })]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([inputs, runDetail, issueRuns]);

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("run_input:changed", { run_id: runId, issue_id: issueId, kind: "steer_comment" })]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([inputs, runDetail, issueRuns, comments]);

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("run_input:changed", { id: "inp-2", run_id: runId, chat_id: chatId })]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([inputs, chatDetail, chatPaged]);
});

test("chat:changed, chat_message:changed, and chat:deleted sync chat caches", () => {
  const list = workKeys.chats(ws);
  const detail = workKeys.chat(ws, chatId);
  const paged = workKeys.chat(ws, chatId, { beforeTurnSeq: 10 });
  const eventsKey = workKeys.chatRunEvents(ws, chatId, runId);
  const suggestions = workKeys.chatSuggestions(ws, chatId, "msg-1");
  const workloadKey = workKeys.agentWorkload(ws);
  const summonsKey = workKeys.issueSummons(ws, issueId);
  const otherDetail = workKeys.chat(ws, "other-chat");
  const otherWsList = workKeys.chats(otherWs);
  const keys: QueryKey[] = [list, detail, paged, eventsKey, suggestions, workloadKey, summonsKey, otherDetail, otherWsList];

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("chat:changed", { id: chatId })]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([
    list, detail, paged, workloadKey, summonsKey,
  ]);

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("chat_message:changed", { id: "msg-1", chat_id: chatId })]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([list, detail, paged, suggestions]);

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("chat:deleted", { id: chatId })]);
  expect(client.getQueryState(detail)).toBeUndefined();
  expect(client.getQueryState(paged)).toBeUndefined();
  expect(client.getQueryState(eventsKey)).toBeUndefined();
  expect(client.getQueryState(list)?.isInvalidated).toBe(true);
  expect(client.getQueryState(workloadKey)?.isInvalidated).toBe(true);
  expect(client.getQueryState(summonsKey)?.isInvalidated).toBe(true);
  expect(client.getQueryState(otherDetail)?.isInvalidated).toBe(false);
  expect(client.getQueryState(otherWsList)?.isInvalidated).toBe(false);
});

test("chat-scoped run:changed updates chat caches without invalidating issue runs", () => {
  const chatList = workKeys.chats(ws);
  const chatDetail = workKeys.chat(ws, chatId);
  const chatPaged = workKeys.chat(ws, chatId, { limit: 20 });
  const runInputs = workKeys.runInputs(ws, runId);
  const issueRuns = workKeys.issueRuns(ws, issueId);
  const generalRuns = workKeys.runs(ws);
  const otherChat = workKeys.chat(ws, "other-chat");
  const keys: QueryKey[] = [chatList, chatDetail, chatPaged, runInputs, issueRuns, generalRuns, otherChat];

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("run:changed", {
    id: runId,
    scope: "chat",
    issue_id: null,
    chat_id: chatId,
    status: "running",
  })]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([
    chatList, chatDetail, chatPaged, runInputs,
  ]);
});

test("chat-scoped run_event:created incrementally refreshes chatRunEventsQueryOptions", async () => {
  const listChatRunEvents = vi.fn<ApiClient["listChatRunEvents"]>()
    .mockResolvedValueOnce({
      events: [{ seq: 1, kind: "message", payload: { type: "delta", delta: "A" }, createdAt: "2026-11-27T01:00:00Z" }],
      hasMore: false,
      nextAfterSeq: 1,
    })
    .mockResolvedValueOnce({
      events: [{ seq: 2, kind: "message", payload: { type: "delta", delta: "B" }, createdAt: "2026-11-27T01:00:01Z" }],
      hasMore: false,
      nextAfterSeq: 2,
    });
  const api = { ...createApiClient({ baseUrl: "" }), listChatRunEvents };
  const observer = new QueryObserver(client, chatRunEventsQueryOptions(api, ws, chatId, runId));
  const unsubscribe = observer.subscribe(() => {});
  try {
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.nextAfterSeq).toBe(1));
    applyRealtimeEvents(client, ws, [event("run_event:created", { run_id: runId, chat_id: chatId, seq: 2 })]);
    await vi.waitFor(() => expect(observer.getCurrentResult().data?.nextAfterSeq).toBe(2));
    expect(observer.getCurrentResult().data?.events.map(e => e.seq)).toEqual([1, 2]);
    expect(listChatRunEvents.mock.calls.map(([, , input]) => input?.afterSeq)).toEqual([0, 1]);
  } finally {
    unsubscribe();
  }
});

test("inbox:changed invalidates all inbox tabs only in the matching workspace", () => {
  const activeTab = workKeys.inbox(ws, "inbox");
  const snoozedTab = workKeys.inbox(ws, "snoozed");
  const archivedTab = workKeys.inbox(ws, "archived");
  const otherWsTab = workKeys.inbox(otherWs, "inbox");
  const keys: QueryKey[] = [activeTab, snoozedTab, archivedTab, otherWsTab];

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [
    event("inbox:changed", {}, otherWs),
    event("inbox:changed", {}),
  ]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([activeTab, snoozedTab, archivedTab]);
});

test("issue_pr:changed invalidates pull requests and issue detail queries for the workspace", () => {
  const prsById = workKeys.issuePullRequests(ws, issueId);
  const prsByIdentifier = workKeys.issuePullRequests(ws, "BAT-42");
  const otherPrs = workKeys.issuePullRequests(ws, "issue-2");
  const issueById = workKeys.issue(ws, issueId);
  const issueByIdentifier = workKeys.issue(ws, "BAT-42");
  const otherIssue = workKeys.issue(ws, "issue-2");
  const otherWsPrs = workKeys.issuePullRequests(otherWs, issueId);
  const keys: QueryKey[] = [prsById, prsByIdentifier, otherPrs, issueById, issueByIdentifier, otherIssue, otherWsPrs];

  for (const key of keys) client.setQueryData(key, "initial");
  client.setQueryData(issueById, { id: issueId, identifier: "BAT-42" });

  applyRealtimeEvents(client, ws, [
    event("issue_pr:changed", { issue_id: issueId }, otherWs),
    event("issue_pr:changed", { issue_id: issueId }),
  ]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([
    prsById, prsByIdentifier, issueById, issueByIdentifier,
  ]);

  for (const key of keys) client.setQueryData(key, "initial");
  applyRealtimeEvents(client, ws, [event("issue_pr:changed", {})]);
  expect(keys.filter(key => client.getQueryState(key)?.isInvalidated)).toEqual([
    prsById, prsByIdentifier, otherPrs, issueById, issueByIdentifier, otherIssue,
  ]);
});
