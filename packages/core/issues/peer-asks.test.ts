// @vitest-environment node
import { MutationObserver, QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  createApiClient,
  issuePeerAsksQueryOptions,
  knownRunTriggerKinds,
  PeerAskEnvelopeSchema,
  PeerAskListEnvelopeSchema,
  PeerAskResumeStateSchema,
  PeerAskSchema,
  PeerAskStatusSchema,
  RunInputKindSchema,
  useCancelPeerAskMutation,
  useIssuePeerAsks,
  useReplyPeerAskMutation,
  useSendChatMessage,
  useUpdateChat,
  workKeys,
} from "../index";

const now = "2026-12-02T01:00:00Z";
const later = "2026-12-02T01:15:00Z";
const ws = "22222222-2222-4222-8222-222222222222";
const issueId = "issue-42";

const wirePeerAsk = {
  id: "ask-1",
  workspace_id: ws,
  issue_id: issueId,
  asker_agent_id: "agent-claude",
  asker_run_id: "run-asker-1",
  target_agent_id: "agent-codex",
  ask_comment_id: "comment-ask-1",
  parent_ask_id: null,
  depth: 0,
  status: "pending",
  resolution: "",
  target_run_id: "run-target-1",
  reply_comment_id: null,
  resume_state: "none",
  resume_run_id: null,
  question_body: "Should the migration lock peer_asks after run_inputs?",
  reply_body: "",
  expires_at: later,
  resolved_at: null,
  created_at: now,
  updated_at: now,
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async importOriginal => {
  const actual = await importOriginal<typeof import("@tanstack/react-query")>();
  return {
    ...actual,
    useQueryClient: () => client,
    useQuery: (options: ConstructorParameters<typeof QueryObserver>[1]) => {
      const observer = new actual.QueryObserver(client, options);
      return observer.getCurrentResult();
    },
    useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
      mutateAsync: new actual.MutationObserver(client, options).mutate,
    }),
  };
});

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("peer ask schemas and v1.1 run trigger/input kinds parse wire payloads and unknown fallbacks", () => {
  expect(PeerAskStatusSchema.parse("pending")).toBe("pending");
  expect(PeerAskStatusSchema.parse("answered")).toBe("answered");
  expect(PeerAskStatusSchema.parse("failed")).toBe("failed");
  expect(PeerAskStatusSchema.parse("expired")).toBe("expired");
  expect(PeerAskStatusSchema.parse("cancelled")).toBe("cancelled");
  expect(PeerAskStatusSchema.parse("future_status")).toBe("unknown");

  expect(PeerAskResumeStateSchema.parse("none")).toBe("none");
  expect(PeerAskResumeStateSchema.parse("pending")).toBe("pending");
  expect(PeerAskResumeStateSchema.parse("enqueued")).toBe("enqueued");
  expect(PeerAskResumeStateSchema.parse("skipped")).toBe("skipped");
  expect(PeerAskResumeStateSchema.parse("future_state")).toBe("unknown");

  const parsed = PeerAskSchema.parse(wirePeerAsk);
  expect(parsed).toEqual({
    id: "ask-1",
    workspaceId: ws,
    issueId,
    askerAgentId: "agent-claude",
    askerRunId: "run-asker-1",
    targetAgentId: "agent-codex",
    askCommentId: "comment-ask-1",
    parentAskId: null,
    depth: 0,
    status: "pending",
    resolution: "",
    targetRunId: "run-target-1",
    replyCommentId: null,
    resumeState: "none",
    resumeRunId: null,
    questionBody: "Should the migration lock peer_asks after run_inputs?",
    replyBody: "",
    expiresAt: later,
    resolvedAt: null,
    createdAt: now,
    updatedAt: now,
  });

  expect(PeerAskListEnvelopeSchema.parse({ peer_asks: null })).toEqual({ peer_asks: [] });
  expect(PeerAskEnvelopeSchema.parse({ peer_ask: wirePeerAsk })).toEqual(parsed);

  expect(knownRunTriggerKinds).toEqual(
    expect.arrayContaining(["wakeup", "peer_ask", "peer_reply", "checkpoint_continue"]),
  );
  expect(RunInputKindSchema.parse("peer_ask")).toBe("peer_ask");
  expect(RunInputKindSchema.parse("peer_reply")).toBe("peer_reply");
});

test("peer ask query, reply & cancel mutations, realtime sync, and multi-agent chat mutations wire cleanly", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith(`/api/issues/${issueId}/peer-asks`) && method === "GET") {
      return Response.json({ peer_asks: [wirePeerAsk] });
    }
    if (url.endsWith(`/api/issues/${issueId}/peer-asks/ask-1/reply`) && method === "POST") {
      return Response.json({
        peer_ask: {
          ...wirePeerAsk,
          status: "answered",
          resolution: "human_reply",
          reply_comment_id: "comment-reply-1",
          reply_body: (body as { body: string }).body,
          resume_state: "enqueued",
          resume_run_id: "run-resume-1",
          resolved_at: later,
          updated_at: later,
        },
      });
    }
    if (url.endsWith(`/api/issues/${issueId}/peer-asks/ask-1/cancel`) && method === "POST") {
      return Response.json({
        peer_ask: {
          ...wirePeerAsk,
          status: "cancelled",
          resolution: "cancelled_by_member",
          resolved_at: later,
          updated_at: later,
        },
      });
    }
    if (url.endsWith("/api/chats/chat-9") && method === "PATCH") {
      return Response.json({
        chat: {
          id: "chat-9",
          workspace_id: ws,
          owner_user_id: "user-1",
          agent_id: (body as { agent_id: string }).agent_id,
          title: "Architecture Chat",
          created_at: now,
          updated_at: later,
        },
      });
    }
    if (url.endsWith("/api/chats/chat-9/messages") && method === "POST") {
      return Response.json({
        message: {
          id: "msg-9",
          chat_id: "chat-9",
          turn_seq: 2,
          role: "user",
          author_type: "member",
          author_id: "user-1",
          body: (body as { body: string }).body,
          run_id: "run-chat-9",
          created_at: later,
        },
        run: null,
        run_input: null,
      }, { status: 201 });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  await expect(client.fetchQuery(issuePeerAsksQueryOptions(api, ws, issueId))).resolves.toMatchObject({
    peer_asks: [{ id: "ask-1", status: "pending" }],
  });
  expect(useIssuePeerAsks(api, ws, issueId).data?.peer_asks).toHaveLength(1);

  // Reply mutation invalidates issuePeerAsks, comments, and issueRuns.
  client.setQueryData(workKeys.issuePeerAsks(ws, issueId), { peer_asks: [] });
  client.setQueryData(workKeys.comments(ws, issueId), { comments: [], truncated: false });
  client.setQueryData(workKeys.issueRuns(ws, issueId), { runs: [] });

  const answered = await useReplyPeerAskMutation(api, ws).mutateAsync({
    issueRef: issueId,
    issueId,
    askId: "ask-1",
    body: "Yes, rank 15 comes right after run_inputs.",
  });
  expect(answered.status).toBe("answered");
  expect(answered.resumeState).toBe("enqueued");
  expect(calls.find(call => call.url.endsWith("/reply"))).toEqual({
    url: `https://baton.test/api/issues/${issueId}/peer-asks/ask-1/reply`,
    method: "POST",
    body: { body: "Yes, rank 15 comes right after run_inputs." },
  });
  expect(client.getQueryState(workKeys.issuePeerAsks(ws, issueId))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.comments(ws, issueId))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issueRuns(ws, issueId))?.isInvalidated).toBe(true);

  // Cancel mutation invalidates issuePeerAsks and issueRuns.
  client.setQueryData(workKeys.issuePeerAsks(ws, issueId), { peer_asks: [] });
  client.setQueryData(workKeys.issueRuns(ws, issueId), { runs: [] });

  const cancelled = await useCancelPeerAskMutation(api, ws).mutateAsync({
    issueRef: issueId,
    askId: "ask-1",
  });
  expect(cancelled.status).toBe("cancelled");
  expect(calls.find(call => call.url.endsWith("/cancel"))).toEqual({
    url: `https://baton.test/api/issues/${issueId}/peer-asks/ask-1/cancel`,
    method: "POST",
    body: {},
  });
  expect(client.getQueryState(workKeys.issuePeerAsks(ws, issueId))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.issueRuns(ws, issueId))?.isInvalidated).toBe(true);

  // Realtime peer_ask:changed invalidates issuePeerAsks.
  client.setQueryData(workKeys.issuePeerAsks(ws, issueId), { peer_asks: [] });
  applyRealtimeEvents(client, ws, [{
    type: "peer_ask:changed",
    workspace_id: ws,
    actor: null,
    payload: { issue_id: issueId },
  }]);
  expect(client.getQueryState(workKeys.issuePeerAsks(ws, issueId))?.isInvalidated).toBe(true);

  // Multi-agent chat updateChat and sendChatMessage serialize agent_id and update/invalidate chat caches.
  client.setQueryData(workKeys.chat(ws, "chat-9"), {
    chat: {
      id: "chat-9",
      workspaceId: ws,
      ownerUserId: "user-1",
      agentId: "agent-claude",
      title: "Architecture Chat",
      visibility: "private",
      autoMode: false,
      nextTurnSeq: 1,
      pendingDraftRecovery: null,
      archivedAt: null,
      createdAt: now,
      updatedAt: now,
    },
    messages: [],
    activeRun: null,
    queuedRuns: [],
    runSummaries: [],
    pendingDraftRecovery: null,
  });
  client.setQueryData(workKeys.chats(ws), { chats: [], nextCursor: null });

  await useUpdateChat(api, ws).mutateAsync({ id: "chat-9", input: { agentId: "agent-codex" } });
  expect(calls.find(call => call.url.endsWith("/api/chats/chat-9") && call.method === "PATCH")?.body).toEqual({
    agent_id: "agent-codex",
  });
  expect(client.getQueryState(workKeys.chat(ws, "chat-9"))?.isInvalidated).toBe(true);
  expect(client.getQueryState(workKeys.chats(ws))?.isInvalidated).toBe(true);

  await useSendChatMessage(api, ws).mutateAsync({
    id: "chat-9",
    input: { body: "Review the diff", agentId: "agent-codex", busy_action: "queue" },
  });
  expect(calls.find(call => call.url.endsWith("/api/chats/chat-9/messages") && call.method === "POST")?.body).toEqual({
    body: "Review the diff",
    agent_id: "agent-codex",
    busy_action: "queue",
  });
});
