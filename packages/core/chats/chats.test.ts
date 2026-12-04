import { MutationObserver, QueryClient, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, expectTypeOf, test, vi } from "vitest";
import {
  ApiError,
  ChatDetailSchema,
  ChatMessageSchema,
  ChatSchema,
  ChatSuggestionListSchema,
  PublishedIssueBundleSchema,
  SendChatMessageResponseSchema,
  StopChatRunResponseSchema,
  SynthesizedChatDraftSchema,
  chatQueryOptions,
  chatRunEventsQueryOptions,
  chatsInfiniteQueryOptions,
  chatsQueryOptions,
  createApiClient,
  hideChatFollowUpMarker,
  useAckChatDraftRecovery,
  useArchiveChat,
  useCreateChat,
  useDeleteChat,
  usePublishChatIssueBundleMutation,
  useRestoreChat,
  useSendChatMessage,
  useStopChatRun,
  useSynthesizeChatDraftMutation,
  useUpdateChat,
  workKeys,
  type ApiClient,
  type UpdateChatInput,
  type SendChatMessageInput,
} from "../index";

const now = "2026-11-27T01:00:00Z";
const ws = "ws-1";
const chatId = "chat/1";
const runId = "run/1";

test.each([
  { body: "正文", question: "下一步是什么？" },
  { body: "Reply", question: "What comes next?" },
])("hides streamed follow-up markers after $body", ({ body, question }) => {
  const marker = "<baton-followups>";
  const cases = [
    { text: body, expected: body },
    { text: `${body}  \n`, expected: `${body}  \n` },
    { text: `${body}  \n\n${marker}\n${question}\n</baton-followups>`, expected: body },
    { text: `${body}\n${marker}\n${question}`, expected: body },
    { text: `${body}\n<baton-followups\n${question}`, expected: body },
    { text: `${body} 1 < 2 and <b>bold</b>`, expected: `${body} 1 < 2 and <b>bold</b>` },
    { text: `${body} <b>`, expected: `${body} <b>` },
    { text: `${body} <baton-folklore`, expected: `${body} <baton-folklore` },
  ];
  for (let length = 1; length < marker.length; length++) {
    cases.push({ text: `${body} \n${marker.slice(0, length)}`, expected: body });
  }
  for (const { text, expected } of cases) {
    expect(hideChatFollowUpMarker(text), JSON.stringify(text)).toBe(expected);
  }
});

test("a chat update or message cannot override the assigned agent", () => {
  expectTypeOf<Extract<keyof UpdateChatInput, "agentId" | "agent_id">>().toBeNever();
  expectTypeOf<Extract<keyof SendChatMessageInput, "agentId" | "agent_id">>().toBeNever();
});

const wireChat = {
  id: chatId,
  workspace_id: ws,
  owner_user_id: "user-1",
  agent_id: "agent-1",
  title: "Debug build",
  next_turn_seq: 2,
  pending_draft_recovery: null,
  archived_at: null,
  created_at: now,
  updated_at: now,
};

const parsedChat = {
  id: chatId,
  workspaceId: ws,
  ownerUserId: "user-1",
  agentId: "agent-1",
  title: "Debug build",
  visibility: "private",
  autoMode: false,
  pendingWakeups: 0,
  nextTurnSeq: 2,
  pendingDraftRecovery: null,
  archivedAt: null,
  createdAt: now,
  updatedAt: now,
};

const wireMessage = {
  id: "msg-1",
  chat_id: chatId,
  turn_seq: 1,
  role: "user",
  author_type: "member",
  author_id: "user-1",
  body: "Hello",
  run_id: runId,
  steered_run_id: null,
  status: "committed",
  created_at: now,
  updated_at: now,
};

const parsedMessage = {
  id: "msg-1",
  chatId,
  turnSeq: 1,
  role: "user",
  authorType: "member",
  authorId: "user-1",
  body: "Hello",
  runId,
  wakeupId: null,
  steeredRunId: null,
  status: "committed",
  createdAt: now,
  updatedAt: now,
};

const wireRun = {
  id: runId,
  workspace_id: ws,
  scope: "chat",
  issue_id: null,
  chat_id: chatId,
  squad_id: null,
  agent_id: "agent-1",
  runtime_id: "rt-1",
  trigger_kind: "chat",
  triggered_by_type: "member",
  triggered_by_id: "user-1",
  status: "running",
  attempt: 1,
  retry_of_run_id: null,
  failure_kind: "",
  failure_message: "",
  steerable: true,
  run_mode: "rpc",
  claimed_at: now,
  started_at: now,
  finished_at: null,
  last_heartbeat_at: now,
  created_at: now,
  updated_at: now,
};

const wireRunInput = {
  id: "inp-1",
  run_id: runId,
  kind: "steer_chat",
  source_comment_id: null,
  source_chat_message_id: "msg-2",
  author_type: "member",
  author_id: "user-1",
  body: "Also check lint",
  status: "pending",
  failure_reason: "",
  fallback_run_id: null,
  delivered_at: null,
  created_at: now,
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => ({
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

test("chat schemas apply defaults and unknown enum fallbacks", () => {
  const minimalChat = ChatSchema.parse({
    id: "chat-2",
    workspace_id: ws,
    owner_user_id: "user-1",
    agent_id: "agent-1",
    title: "New",
    created_at: now,
    updated_at: now,
  });
  expect(minimalChat).toMatchObject({ nextTurnSeq: 0, pendingWakeups: 0, pendingDraftRecovery: null, archivedAt: null });

  const futureMessage = ChatMessageSchema.parse({
    id: "msg-future",
    chat_id: chatId,
    turn_seq: 3,
    role: "system_future",
    author_type: "bot_future",
    author_id: "a",
    body: "Text",
    status: "future_status",
    created_at: now,
  });
  expect(futureMessage).toMatchObject({
    role: "unknown",
    authorType: "unknown",
    status: "unknown",
    runId: null,
    steeredRunId: null,
    wakeupId: null,
    updatedAt: now,
  });

  expect(ChatMessageSchema.parse({
    ...wireMessage,
    id: "msg-autopilot",
    author_type: "autopilot",
    author_id: "ap-1",
  })).toMatchObject({
    authorType: "autopilot",
    authorId: "ap-1",
  });

  const detail = ChatDetailSchema.parse({
    chat: { ...wireChat, pending_wakeups: 2 },
    messages: [{ ...wireMessage, wakeup_id: "wk-1" }],
    active_run: wireRun,
    queued_runs: [],
    pending_draft_recovery: { run_id: runId, body: "Draft text" },
  });
  expect(detail.chat.pendingWakeups).toBe(2);
  expect(detail.messages[0]?.wakeupId).toBe("wk-1");
  expect(detail.activeRun).toMatchObject({ id: runId, scope: "chat", issueId: null, chatId, steerable: true, runMode: "rpc" });
  expect(detail.pendingDraftRecovery).toEqual({ runId, body: "Draft text" });

  const sent = SendChatMessageResponseSchema.parse({
    message: wireMessage,
    run: null,
    run_input: wireRunInput,
  });
  expect(sent.run).toBeNull();
  expect(sent.runInput).toMatchObject({ id: "inp-1", kind: "steer_chat", sourceChatMessageId: "msg-2" });

  const stopped = StopChatRunResponseSchema.parse({
    run: { ...wireRun, status: "cancelled" },
    restored_draft: "Unsent prompt",
  });
  expect(stopped.run.status).toBe("cancelled");
  expect(stopped.restoredDraft).toBe("Unsent prompt");

  const defaultBatch = ChatSuggestionListSchema.parse({
    message_id: "msg-2",
    suggestions: [],
  });
  expect(defaultBatch).toMatchObject({ messageId: "msg-2", suggestions: [], canRefresh: false, pending: false });

  const pendingBatch = ChatSuggestionListSchema.parse({
    message_id: "msg-2",
    suggestions: [],
    can_refresh: false,
    pending: true,
  });
  expect(pendingBatch.pending).toBe(true);
});

test("chat API client functions call the frozen endpoints and serialize parameters", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ chats: [wireChat], next_cursor: "cur-1" }))
    .mockResolvedValueOnce(Response.json({ chat: wireChat }, { status: 201 }))
    .mockResolvedValueOnce(Response.json({
      chat: wireChat, messages: [wireMessage], active_run: wireRun, queued_runs: [], pending_draft_recovery: null,
    }))
    .mockResolvedValueOnce(Response.json({ chat: { ...wireChat, title: "Updated" } }))
    .mockResolvedValueOnce(Response.json({ message: wireMessage, run: wireRun, run_input: null }, { status: 201 }))
    .mockResolvedValueOnce(Response.json({
      events: [{ seq: 1, kind: "message", payload: { type: "delta", delta: "hi" }, created_at: now }],
      has_more: false,
      next_after_seq: 1,
    }))
    .mockResolvedValueOnce(Response.json({ run: { ...wireRun, status: "cancelled" }, restored_draft: "Hello" }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(Response.json({ chat: { ...wireChat, archived_at: now } }))
    .mockResolvedValueOnce(Response.json({ chat: wireChat }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(api.listChats({ includeArchived: true, limit: 25, cursor: "c0" })).resolves.toEqual({
    chats: [{ ...parsedChat, pinnedAt: null, running: false, unread: false }],
    nextCursor: "cur-1",
  });
  await expect(api.createChat({ agent_id: "agent-1", title: "Debug build" })).resolves.toEqual(parsedChat);
  await expect(api.getChat(chatId, { limit: 50, beforeTurnSeq: 10 })).resolves.toMatchObject({
    chat: parsedChat,
    messages: [parsedMessage],
    activeRun: { id: runId },
    queuedRuns: [],
    pendingDraftRecovery: null,
  });
  await expect(api.updateChat(chatId, { title: "Updated" })).resolves.toEqual({ ...parsedChat, title: "Updated" });
  await expect(api.sendChatMessage(chatId, {
    body: "Hello",
    client_op_id: "op-1",
    busy_action: "steer",
    target_run_id: runId,
  })).resolves.toMatchObject({ message: parsedMessage, run: { id: runId }, runInput: null });
  await expect(api.listChatRunEvents(chatId, runId, { afterSeq: 0, limit: 100 })).resolves.toEqual({
    events: [{ seq: 1, kind: "message", payload: { type: "delta", delta: "hi" }, createdAt: now }],
    hasMore: false,
    nextAfterSeq: 1,
  });
  await expect(api.stopChatRun(chatId, runId)).resolves.toMatchObject({
    run: { id: runId, status: "cancelled" },
    restoredDraft: "Hello",
  });
  await expect(api.ackChatDraftRecovery(chatId, runId)).resolves.toBeUndefined();
  await expect(api.archiveChat(chatId)).resolves.toMatchObject({ archivedAt: now });
  await expect(api.restoreChat(chatId)).resolves.toEqual(parsedChat);
  await expect(api.deleteChat(chatId)).resolves.toBeUndefined();

  expect(fetch.mock.calls.map(([url, init]) => [init?.method, url])).toEqual([
    ["GET", "/api/chats?include_archived=true&limit=25&cursor=c0"],
    ["POST", "/api/chats"],
    ["GET", "/api/chats/chat%2F1?limit=50&before_turn_seq=10"],
    ["PATCH", "/api/chats/chat%2F1"],
    ["POST", "/api/chats/chat%2F1/messages"],
    ["GET", "/api/chats/chat%2F1/runs/run%2F1/events?after_seq=0&limit=100"],
    ["POST", "/api/chats/chat%2F1/runs/run%2F1/stop"],
    ["POST", "/api/chats/chat%2F1/draft-recovery/ack"],
    ["POST", "/api/chats/chat%2F1/archive"],
    ["POST", "/api/chats/chat%2F1/restore"],
    ["DELETE", "/api/chats/chat%2F1"],
  ]);
  expect(JSON.parse(String(fetch.mock.calls[4]?.[1]?.body))).toEqual({
    body: "Hello",
    client_op_id: "op-1",
    busy_action: "steer",
    target_run_id: runId,
  });
  expect(JSON.parse(String(fetch.mock.calls[7]?.[1]?.body))).toEqual({ run_id: runId });
});

test("chat work keys and chatRunEventsQueryOptions drain event pages incrementally", async () => {
  const listEvents = vi.fn<ApiClient["listChatRunEvents"]>()
    .mockResolvedValueOnce({
      events: [{ seq: 1, kind: "message", payload: { type: "delta", delta: "a" }, createdAt: now }],
      hasMore: true,
      nextAfterSeq: 1,
    })
    .mockResolvedValueOnce({
      events: [{ seq: 2, kind: "message", payload: { type: "delta", delta: "b" }, createdAt: now }],
      hasMore: false,
      nextAfterSeq: 2,
    })
    .mockResolvedValueOnce({
      events: [{ seq: 3, kind: "message", payload: { type: "turn_end", texts: ["ab"], thinkings: [] }, createdAt: now }],
      hasMore: false,
      nextAfterSeq: 3,
    });
  const api = { ...createApiClient({ baseUrl: "" }), listChatRunEvents: listEvents };

  expect(chatsQueryOptions(api, ws).queryKey).toEqual(workKeys.chats(ws));
  expect(chatQueryOptions(api, ws, chatId).queryKey).toEqual(workKeys.chat(ws, chatId));

  const opts = chatRunEventsQueryOptions(api, ws, chatId, runId);
  expect(opts.queryKey).toEqual(workKeys.chatRunEvents(ws, chatId, runId));

  const first = await client.fetchQuery(opts);
  expect(first.events.map(e => e.seq)).toEqual([1, 2]);
  await client.invalidateQueries({ queryKey: opts.queryKey });
  const second = await client.fetchQuery(opts);
  expect(second.events.map(e => e.seq)).toEqual([1, 2, 3]);
  expect(listEvents.mock.calls.map(([, , input]) => input?.afterSeq)).toEqual([0, 1, 2]);
});

test("chat mutations invalidate or remove the expected workspace query caches", async () => {
  const listActive = workKeys.chats(ws);
  const listArchived = workKeys.chats(ws, { includeArchived: true });
  const detail = workKeys.chat(ws, chatId);
  const pagedDetail = workKeys.chat(ws, chatId, { beforeTurnSeq: 5 });
  const runEvents = workKeys.chatRunEvents(ws, chatId, runId);
  const runInputs = workKeys.runInputs(ws, runId);
  const otherDetail = workKeys.chat(ws, "other-chat");
  const otherWsList = workKeys.chats("other-ws");
  const allKeys: QueryKey[] = [
    listActive, listArchived, detail, pagedDetail, runEvents, runInputs, otherDetail, otherWsList,
  ];
  const seed = () => {
    for (const key of allKeys) client.setQueryData(key, "before");
  };
  const invalidated = () => allKeys.filter(key => client.getQueryState(key)?.isInvalidated);

  const api = {
    ...createApiClient({ baseUrl: "" }),
    createChat: vi.fn().mockResolvedValue(parsedChat),
    updateChat: vi.fn().mockResolvedValue(parsedChat),
    sendChatMessage: vi.fn().mockResolvedValue({
      message: parsedMessage,
      run: null,
      runInput: { id: "inp-1", runId, kind: "steer_chat", sourceCommentId: null, sourceChatMessageId: "msg-1",
        authorType: "member", authorId: "u-1", body: "Hi", status: "pending", failureReason: "",
        fallbackRunId: null, deliveredAt: null, createdAt: now },
    }),
    stopChatRun: vi.fn().mockResolvedValue({ run: { id: runId }, restoredDraft: null }),
    ackChatDraftRecovery: vi.fn().mockResolvedValue(undefined),
    archiveChat: vi.fn().mockResolvedValue(parsedChat),
    restoreChat: vi.fn().mockResolvedValue(parsedChat),
    deleteChat: vi.fn().mockResolvedValue(undefined),
  };

  seed();
  await useCreateChat(api, ws).mutateAsync({ agent_id: "agent-1" });
  expect(invalidated()).toEqual([listActive, listArchived, detail, pagedDetail]);

  seed();
  await useUpdateChat(api, ws).mutateAsync({ id: chatId, input: { title: "New" } });
  expect(invalidated()).toEqual([listActive, listArchived, detail, pagedDetail]);

  seed();
  await useSendChatMessage(api, ws).mutateAsync({ id: chatId, input: { body: "Hi" } });
  expect(invalidated()).toEqual([listActive, listArchived, detail, pagedDetail, runInputs]);

  seed();
  await useStopChatRun(api, ws).mutateAsync({ chatId, runId });
  expect(invalidated()).toEqual([listActive, listArchived, detail, pagedDetail, runInputs]);

  seed();
  await useAckChatDraftRecovery(api, ws).mutateAsync({ chatId, runId });
  expect(invalidated()).toEqual([listActive, listArchived, detail, pagedDetail]);

  seed();
  await useArchiveChat(api, ws).mutateAsync(chatId);
  expect(invalidated()).toEqual([listActive, listArchived, detail, pagedDetail]);

  seed();
  await useRestoreChat(api, ws).mutateAsync(chatId);
  expect(invalidated()).toEqual([listActive, listArchived, detail, pagedDetail]);

  seed();
  await useDeleteChat(api, ws).mutateAsync(chatId);
  expect(client.getQueryState(detail)).toBeUndefined();
  expect(client.getQueryState(pagedDetail)).toBeUndefined();
  expect(client.getQueryState(runEvents)).toBeUndefined();
  expect(invalidated()).toEqual([listActive, listArchived]);
});

test("chat queries pin the captured workspaceId and pass signal even when active workspace changes", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ chats: [wireChat], next_cursor: "cur-2" }))
    .mockResolvedValueOnce(Response.json({ chats: [wireChat], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({
      chat: wireChat, messages: [wireMessage], active_run: null, queued_runs: [], pending_draft_recovery: null,
    }))
    .mockResolvedValueOnce(Response.json({ events: [], has_more: false, next_after_seq: 0 }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "ws-B" });

  await client.fetchQuery(chatsQueryOptions(api, "ws-A"));
  await client.fetchInfiniteQuery(chatsInfiniteQueryOptions(api, "ws-A"));
  await client.fetchQuery(chatQueryOptions(api, "ws-A", chatId));
  await client.fetchQuery(chatRunEventsQueryOptions(api, "ws-A", chatId, runId));

  expect(fetch).toHaveBeenCalledTimes(4);
  for (const [, init] of fetch.mock.calls) {
    expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe("ws-A");
    expect(init?.signal).toBeInstanceOf(AbortSignal);
  }
});

test("useSendChatMessage refreshes chat detail on 409 busy-run conflict but not unrelated errors", async () => {
  const detail = workKeys.chat(ws, chatId);
  const listActive = workKeys.chats(ws);
  const busyError = new ApiError("busy", {
    status: 409,
    code: "busy_runs_require_action",
    details: { busy_recipients: [] },
  });
  const otherError = new ApiError("bad", { status: 400, code: "validation" });
  const api = {
    ...createApiClient({ baseUrl: "" }),
    sendChatMessage: vi.fn()
      .mockRejectedValueOnce(busyError)
      .mockRejectedValueOnce(otherError),
  };

  client.setQueryData(detail, "before");
  client.setQueryData(listActive, "before");
  await expect(useSendChatMessage(api, ws).mutateAsync({ id: chatId, input: { body: "Hi" } })).rejects.toBe(busyError);
  expect(client.getQueryState(detail)?.isInvalidated).toBe(true);
  expect(client.getQueryState(listActive)?.isInvalidated).toBe(true);

  client.setQueryData(detail, "fresh");
  client.setQueryData(listActive, "fresh");
  await expect(useSendChatMessage(api, ws).mutateAsync({ id: chatId, input: { body: "Hi" } })).rejects.toBe(otherError);
  expect(client.getQueryState(detail)?.isInvalidated).toBe(false);
  expect(client.getQueryState(listActive)?.isInvalidated).toBe(false);
});

test("chat synthesis and publish-issue-bundle schemas, endpoints, and cache invalidation", async () => {
  const wireDraft = {
    title: "Implement v0.8.0 failover routing",
    description: "Add fallback routes on agents and retry routing metadata on runs.",
    acceptance_criteria: "- All unit tests pass\n- Zero lint warnings",
    suggested_subtasks: [
      { title: "Update agent schema", description: "Add fallback_routes", depends_on_indices: [] },
      { title: "Wire failover enqueue", description: "Route on quota_exceeded", depends_on_indices: [0] },
    ],
    source_message_ids: ["msg-1", "msg-2"],
  };

  expect(SynthesizedChatDraftSchema.parse(wireDraft)).toEqual({
    title: "Implement v0.8.0 failover routing",
    description: "Add fallback routes on agents and retry routing metadata on runs.",
    acceptanceCriteria: "- All unit tests pass\n- Zero lint warnings",
    suggestedSubtasks: [
      { title: "Update agent schema", description: "Add fallback_routes", dependsOnIndices: [] },
      { title: "Wire failover enqueue", description: "Route on quota_exceeded", dependsOnIndices: [0] },
    ],
    sourceMessageIds: ["msg-1", "msg-2"],
  });

  const wireIssue = (id: string, num: number, parentId: string | null) => ({
    id,
    number: num,
    identifier: `BAT-${num}`,
    title: `Issue ${num}`,
    description: "Details",
    status_key: "todo",
    priority: "high",
    assignee: { type: "squad", id: "squad-1" },
    creator: { type: "member", id: "user-1" },
    project_id: "proj-1",
    parent_id: parentId,
    start_date: null,
    due_date: null,
    position: num * 1000,
    revision: 1,
    created_at: now,
    updated_at: now,
    sub_issue_count: parentId ? 0 : 2,
    sub_issue_done_count: 0,
    waiting_count: 0,
    has_cancelled_blocker: false,
    labels: [],
    attachments: [],
  });

  const wireBundle = {
    parent: wireIssue("issue-parent", 10, null),
    subtasks: [wireIssue("issue-sub-1", 11, "issue-parent"), wireIssue("issue-sub-2", 12, "issue-parent")],
    dependencies_created: 1,
  };

  const parsedBundle = PublishedIssueBundleSchema.parse(wireBundle);
  expect(parsedBundle.parent.identifier).toBe("BAT-10");
  expect(parsedBundle.subtasks.map(sub => sub.identifier)).toEqual(["BAT-11", "BAT-12"]);
  expect(parsedBundle.dependenciesCreated).toBe(1);

  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/chats/chat%2F1/synthesize-draft") && method === "POST") {
      return Response.json(wireDraft);
    }
    if (url.endsWith("/api/chats/chat%2F1/publish-issue-bundle") && method === "POST") {
      return Response.json(wireBundle, { status: 201 });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  const synthesized = await useSynthesizeChatDraftMutation(api, ws).mutateAsync({
    chatId,
    input: { messageIds: ["msg-1", "msg-2"] },
  });
  expect(synthesized.suggestedSubtasks).toHaveLength(2);
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/chats/chat%2F1/synthesize-draft",
    method: "POST",
    body: { message_ids: ["msg-1", "msg-2"] },
  });

  const chatKey = workKeys.chat(ws, chatId);
  const issuesKey = workKeys.issues(ws, {});
  const graphKey = workKeys.issueSubtaskGraph(ws, "issue-parent");
  const squadGraphKey = workKeys.squadActiveGraph(ws, "squad-1");
  const projectsKey = workKeys.projects(ws);
  client.setQueryData(chatKey, { seeded: true });
  client.setQueryData(issuesKey, { seeded: true });
  client.setQueryData(graphKey, { seeded: true });
  client.setQueryData(squadGraphKey, { seeded: true });
  client.setQueryData(projectsKey, { seeded: true });

  const published = await usePublishChatIssueBundleMutation(api, ws).mutateAsync({
    chatId,
    input: {
      sourceMessageId: "msg-2",
      title: "Implement v0.8.0 failover routing",
      description: "Full plan",
      acceptanceCriteria: "Tests pass",
      projectId: "proj-1",
      priority: "high",
      assignee: { type: "squad", id: "squad-1" },
      issueTypeKey: "task",
      customFields: { service_name: "gateway" },
      subtasks: [
        { title: "Step 1", description: "Schema", dependsOnIndices: [] },
        { title: "Step 2", description: "Enqueue", dependsOnIndices: [0] },
      ],
    },
  });
  expect(published.dependenciesCreated).toBe(1);
  expect(calls.at(-1)).toEqual({
    url: "https://baton.test/api/chats/chat%2F1/publish-issue-bundle",
    method: "POST",
    body: {
      source_message_id: "msg-2",
      title: "Implement v0.8.0 failover routing",
      description: "Full plan",
      acceptance_criteria: "Tests pass",
      project_id: "proj-1",
      priority: "high",
      assignee_type: "squad",
      assignee_id: "squad-1",
      issue_type_key: "task",
      custom_fields: { service_name: "gateway" },
      subtasks: [
        { title: "Step 1", description: "Schema", depends_on_indices: [] },
        { title: "Step 2", description: "Enqueue", depends_on_indices: [0] },
      ],
    },
  });
  expect(client.getQueryState(chatKey)?.isInvalidated).toBe(true);
  expect(client.getQueryState(issuesKey)?.isInvalidated).toBe(true);
  expect(client.getQueryState(graphKey)?.isInvalidated).toBe(true);
  expect(client.getQueryState(squadGraphKey)?.isInvalidated).toBe(true);
  expect(client.getQueryState(projectsKey)?.isInvalidated).toBe(true);
});
