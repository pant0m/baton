import {
  AgentSchema, AgentWorkloadSchema, RuntimeSchema,
  applyRealtimeEvents,
  chatDraftStorageKey,
  createApiClient,
  createChatDraftStore,
  createMemoryStorage,
  paths,
  RunEventPageSchema,
  workKeys,
  type StorageAdapter,
} from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { issue } from "../issues/issue-test-support";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { formatRunDuration } from "../runs/run-display";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent, archivedAgent, click, fill, me, setup, workspace } from "../test-support";
import { describeChatExecutor } from "./chat-composer";
import { ChatDetailPage } from "./chat-detail-page";
import { reconstructChatStream } from "./chat-stream-turn";
import { ChatsPage, ChatsWorkbench } from "./chats-page";
import { NewChatDialog } from "./new-chat-dialog";

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

/** Like mountSettings, but at a given route so the workbench can tell which chat is selected. */
function mountChatRoute(
  children: ReactNode,
  pathname: string,
  respond: (path: string, method: string, search: URLSearchParams) => Response | Promise<Response>,
) {
  const writes: { path: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, options) => {
    const requestUrl = new URL(String(url));
    const method = options?.method ?? "GET";
    const body: unknown = typeof options?.body === "string" ? JSON.parse(options.body) : undefined;
    if (method !== "GET") writes.push({ path: requestUrl.pathname, method, body });
    return respond(requestUrl.pathname, method, requestUrl.searchParams);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    writes,
    ...setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>{children}</WorkspaceGuard></AuthGuard>, {
      api, cachedMe: me, navigation: { pathname },
    }),
  };
}

const time = "2026-11-27T01:00:00Z";
const laterTime = "2026-11-27T02:00:00Z";

const runtimeMac = {
  id: "rt-mac",
  workspace_id: workspace.id,
  owner_user_id: "bob",
  machine_id: "machine-mac",
  machine_name: "Mac mini",
  cli_kind: "pi",
  cli_version: "1.6.1",
  max_concurrency: 2,
  boot_id: "boot-1",
  generation: 1,
  last_heartbeat_at: time,
  created_at: time,
  updated_at: time,
  online: true,
};

const boundAgent = {
  ...activeAgent,
  id: "agent-mac",
  name: "Coder Bot",
  description: "Handles code reviews",
  runtime_id: runtimeMac.id,
};

const retiredBoundAgent = {
  ...archivedAgent,
  id: "agent-retired",
  name: "Old Bot",
  runtime_id: runtimeMac.id,
};

const memberList = [
  { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
  { user_id: "bob", name: "Bob", email: "bob@example.test", role: "admin" },
];

function wireChat(overrides: Record<string, unknown> = {}) {
  return {
    id: "chat-1",
    workspace_id: workspace.id,
    owner_user_id: "alice",
    agent_id: boundAgent.id,
    title: "排查构建失败",
    next_turn_seq: 2,
    pending_draft_recovery: null,
    archived_at: null,
    created_at: time,
    updated_at: laterTime,
    ...overrides,
  };
}

function wireMessage(overrides: Record<string, unknown> = {}) {
  return {
    id: "msg-1",
    workspace_id: workspace.id,
    chat_id: "chat-1",
    turn_seq: 1,
    role: "user",
    author_type: "member",
    author_id: "alice",
    body: "请帮我检查构建日志",
    run_id: "run-1",
    steered_run_id: null,
    status: "committed",
    created_at: time,
    updated_at: time,
    ...overrides,
  };
}

function wireRun(overrides: Record<string, unknown> = {}) {
  return {
    id: "run-1",
    workspace_id: workspace.id,
    scope: "chat",
    issue_id: null,
    chat_id: "chat-1",
    squad_id: null,
    agent_id: boundAgent.id,
    runtime_id: runtimeMac.id,
    trigger_kind: "chat",
    triggered_by_type: "member",
    triggered_by_id: "alice",
    status: "running",
    attempt: 1,
    retry_of_run_id: null,
    failure_kind: "",
    failure_message: "",
    steerable: true,
    run_mode: "rpc",
    claimed_at: time,
    started_at: time,
    finished_at: null,
    last_heartbeat_at: time,
    created_at: time,
    updated_at: time,
    ...overrides,
  };
}

function makeDeltaEvent(kind: "message" | "thinking", value: string) {
  return { kind, payload: { type: "delta", delta: value }, created_at: time };
}

function makeTurnEndEvent(texts: string[], thinkings: string[]) {
  return { kind: "message", payload: { type: "turn_end", texts, thinkings }, created_at: time };
}

test("createChatDraftStore merges recovered draft and preserves it across fresh reinitialization", () => {
  const storage = createMemoryStorage();
  const scopeA = { userId: me.user.id, workspaceId: workspace.id, chatId: "chat-a" };
  const scopeB = { userId: me.user.id, workspaceId: workspace.id, chatId: "chat-b" };
  const storeA = createChatDraftStore(storage, scopeA);
  const storeB = createChatDraftStore(storage, scopeB);
  expect(storeA.getState().mergeRecoveredDraft("初始问题")).toBe("restored");
  storeB.getState().setDraft("我刚写的新草稿");
  expect(storeB.getState().mergeRecoveredDraft("被停止的旧消息")).toBe("merged");
  expect(storeA.getState().mergeRecoveredDraft("初始问题")).toBe("unchanged");
});

test("reconstructChatStream replaces deltas with turn_end snapshots without double-rendering", () => {
  const parsed = RunEventPageSchema.parse({
    events: [
      { ...makeDeltaEvent("thinking", "先分析 "), seq: 1 },
      { ...makeDeltaEvent("thinking", "日志"), seq: 2 },
      { ...makeDeltaEvent("message", "第一步"), seq: 3 },
      { ...makeDeltaEvent("message", "草稿"), seq: 4 },
      { ...makeTurnEndEvent(["第一步完成。"], ["先分析日志"]), seq: 5 },
      { ...makeDeltaEvent("message", "第二步进行中"), seq: 6 },
    ],
    has_more: false,
    next_after_seq: 6,
  });

  const stream = reconstructChatStream(parsed.events);
  expect(stream.text).toBe("第一步完成。\n\n第二步进行中");
  expect(stream.thinking).toEqual(["先分析日志"]);
});

test("ChatsPage lists private chats, toggles archived filter, and creates a chat with runtime owner disclosure", async () => {
  let resolveCreate: ((response: Response) => void) | undefined;
  const activeChat = wireChat();
  const archivedChat = wireChat({
    id: "chat-archived",
    title: "",
    archived_at: laterTime,
  });

  const { navigation, writes } = mountSettings(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, (path, method, _body, search) => {
    if (path === "/api/chats" && method === "GET") {
      const includeArchived = search.get("include_archived") === "true";
      return Response.json({
        chats: includeArchived ? [activeChat, archivedChat] : [activeChat],
        next_cursor: null,
      });
    }
    if (path === "/api/chats" && method === "POST") {
      return new Promise<Response>(resolve => {
        resolveCreate = resolve;
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent, retiredBoundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(await screen.findByRole("link", { name: "排查构建失败" })).toBeTruthy();
  expect(screen.getByText(t("chatSelectPrompt"))).toBeTruthy();
  const list = screen.getByRole("region", { name: t("chatListLabel") });
  expect(within(list).getByText("Coder Bot")).toBeTruthy();
  expect(within(list).queryByText("pi")).toBeNull();
  click(t("chatFilters"));
  expect(screen.queryByText(t("chatArchivedBadge"))).toBeNull();

  fireEvent.click(screen.getByLabelText(t("chatShowArchived")));
  expect(await screen.findByText(t("chatArchivedBadge"))).toBeTruthy();

  click(t("chatNew"));
  click(t("chatQuickPickerAdvanced"));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText("Coder Bot")).toBeTruthy();
  expect(within(dialog).getByText("pi")).toBeTruthy();
  expect(within(dialog).queryByText("Old Bot")).toBeNull();
  const expectedDisclosure = t("chatPrivacyNotice", { machine: "Mac mini", owner: "Bob" });
  expect(within(dialog).getByText(expectedDisclosure)).toBeTruthy();

  fill(t("chatCreateTitleLabel"), "性能排查");
  click(t("chatCreateSubmit"));

  await waitFor(() => expect(writes).toEqual([
    { path: "/api/chats", method: "POST", body: { agent_id: boundAgent.id, title: "性能排查" } },
  ]));
  // Navigation must wait until server confirms chat creation.
  expect(navigation.push).not.toHaveBeenCalled();

  const created = wireChat({ id: "chat-new", title: "性能排查" });
  await act(async () => {
    resolveCreate?.(Response.json({ chat: created }, { status: 201 }));
  });

  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(paths.chat(workspace.slug, "chat-new")));
});

test("ChatDetailPage renders ordered transcript, status badges, executor disclosure, live stream without duplication, and queued indicator", async () => {
  const initialEvents = [
    makeDeltaEvent("thinking", "思考中…"),
    makeDeltaEvent("message", "流式"),
    makeDeltaEvent("message", "输出"),
    {
      kind: "tool_start",
      payload: { callId: "tool-1", name: "read_logs", args: { path: "build.log" } },
      created_at: time,
    },
  ];
  const finalEvents = [
    ...initialEvents,
    makeTurnEndEvent(["最终流式回答"], ["完整思考步骤"]),
    {
      kind: "tool_end",
      payload: { callId: "tool-1", isError: false, result: "OK", durationMs: 420 },
      created_at: laterTime,
    },
  ];
  let currentEvents: { kind: string; payload: unknown; created_at: string }[] = initialEvents;

  const { client } = mountSettings(<ChatDetailPage id="chat-1" />, (path, _method, _body, search) => {
    if (path === "/api/chats/chat-1") {
      return Response.json({
        chat: wireChat(),
        messages: [
          wireMessage({ id: "m2", turn_seq: 2, role: "assistant", author_type: "agent", author_id: boundAgent.id, body: "部分回复内容", status: "cancelled" }),
          wireMessage({ id: "m1", turn_seq: 1, role: "user", body: "第一条问题", status: "committed" }),
          wireMessage({ id: "m3", turn_seq: 3, role: "assistant", author_type: "agent", author_id: boundAgent.id, body: "执行失败记录", status: "failed" }),
        ],
        active_run: wireRun({ id: "run-live", status: "running", steerable: true }),
        queued_runs: [wireRun({ id: "run-q1", status: "queued", steerable: false })],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/chats/chat-1/runs/run-live/events") {
      const after = Number(search.get("after_seq") ?? "0");
      return Response.json({
        events: currentEvents.slice(after).map((entry, idx) => ({ ...entry, seq: after + idx + 1 })),
        has_more: false,
        next_after_seq: currentEvents.length,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(await screen.findByRole("heading", { name: "排查构建失败" })).toBeTruthy();
  expect(screen.getByRole("link", { name: /Coder Bot/ })).toBeTruthy();
  expect(screen.getByText(t("chatMessageCancelled"))).toBeTruthy();
  expect(screen.getByText(t("chatMessageFailed"))).toBeTruthy();
  expect(await screen.findByText(t("chatQueuedCount", { count: 1 }))).toBeTruthy();

  // Verify turn_seq order: m1 appears before m2 which appears before m3.
  const firstMsg = screen.getByText("第一条问题");
  const secondMsg = screen.getByText("部分回复内容");
  const thirdMsg = screen.getByText("执行失败记录");
  expect(firstMsg.compareDocumentPosition(secondMsg) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(secondMsg.compareDocumentPosition(thirdMsg) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

  // Live streaming text appears, then turn_end replaces deltas without double-rendering.
  expect(await screen.findByText("流式输出")).toBeTruthy();
  expect(screen.getByText(/处理中.*read_logs/u).getAttribute("role")).toBe("status");
  const toolSummary = screen.getByText("read_logs").closest("summary")!;
  expect(toolSummary.closest("details")?.parentElement?.closest("details")?.open).toBe(true);
  expect(within(toolSummary).getByText(/参数.*build\.log/u)).toBeTruthy();

  currentEvents = finalEvents;
  act(() => {
    applyRealtimeEvents(client, workspace.id, [{
      type: "run_event:created",
      workspace_id: workspace.id,
      actor: null,
      payload: { run_id: "run-live", chat_id: "chat-1" },
    }]);
  });

  expect(await screen.findAllByText("最终流式回答")).toHaveLength(1);
  expect(screen.queryByText("流式输出")).toBeNull();
  fireEvent.click(screen.getByText(t("chatStreamThinking")));
  expect(screen.getAllByText("完整思考步骤")).toHaveLength(1);
  expect(screen.getByText(t("chatStreamToolCompleted"))).toBeTruthy();
  expect(within(toolSummary).getByText(/结果.*OK/u)).toBeTruthy();
});

test("Stop merges recovered draft with newer composer draft and calls ackChatDraftRecovery once", async () => {
  let detailState = {
    chat: wireChat(),
    messages: [wireMessage()],
    active_run: wireRun({ id: "run-stop", status: "running", steerable: true }) as ReturnType<typeof wireRun> | null,
    queued_runs: [] as ReturnType<typeof wireRun>[],
    pending_draft_recovery: null as { run_id: string; body: string } | null,
  };

  let releaseStop = () => {};
  const stopReleased = new Promise<void>(resolve => { releaseStop = resolve; });
  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, async (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") return Response.json(detailState);
    if (path === "/api/chats/chat-1/runs/run-stop/events") {
      return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    }
    if (path === "/api/chats/chat-1/runs/run-stop/stop" && method === "POST") {
      await stopReleased;
      detailState = {
        ...detailState,
        messages: [],
        active_run: null,
        pending_draft_recovery: { run_id: "run-stop", body: "原始未开始的问题" },
      };
      return Response.json({
        run: wireRun({ id: "run-stop", status: "cancelled" }),
        restored_draft: "原始未开始的问题",
      });
    }
    if (path === "/api/chats/chat-1/draft-recovery/ack" && method === "POST") {
      detailState = { ...detailState, pending_draft_recovery: null };
      return new Response(null, { status: 204 });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  const composer = await screen.findByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  click(t("chatStop"));
  // A draft typed while the stop is on its way is kept after the recovered one.
  fireEvent.change(composer, { target: { value: "我新补充的想法" } });
  releaseStop();

  await waitFor(() => {
    expect(composer.value).toBe("原始未开始的问题\n\n我新补充的想法");
  });
  expect(screen.getByText(t("chatDraftRecoveredMergedNotice"))).toBeTruthy();

  await waitFor(() => {
    const ackCalls = writes.filter(entry => entry.path === "/api/chats/chat-1/draft-recovery/ack");
    expect(ackCalls).toEqual([
      { path: "/api/chats/chat-1/draft-recovery/ack", method: "POST", body: { run_id: "run-stop" } },
    ]);
  });
});

test("one round button stops a running reply while the composer is empty and sends once it holds a draft", async () => {
  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") {
      return Response.json({
        chat: wireChat(), messages: [wireMessage()], queued_runs: [], pending_draft_recovery: null,
        active_run: wireRun({ id: "run-busy", status: "running", steerable: true }),
      });
    }
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path === "/api/chats/chat-1/runs/run-busy/stop" && method === "POST") {
      return Response.json({ run: wireRun({ id: "run-busy", status: "cancelled" }), restored_draft: null });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  const composer = await screen.findByLabelText(t("chatComposerLabel"));
  const form = composer.closest("form")!;
  const stop = within(form).getByRole("button", { name: t("chatStop") });
  expect(within(form).queryByRole("button", { name: t("chatSend") })).toBeNull();
  expect(stop.getAttribute("aria-keyshortcuts")).toBeNull();

  fireEvent.change(composer, { target: { value: "顺便看看测试" } });
  const send = within(form).getByRole("button", { name: t("chatSend") });
  expect(send).toBe(stop);
  expect(within(form).queryByRole("button", { name: t("chatStop") })).toBeNull();
  expect(send.getAttribute("type")).toBe("submit");
  // The steer or queue choice stays beside the button.
  expect(within(form).getByRole("radio", { name: t("chatBusySteer") })).toBeTruthy();
  fireEvent.focus(send);
  expect(within(form).getByRole("tooltip").textContent).toBe(t("chatSendShortcutHint"));
  expect(send.getAttribute("aria-describedby")).toBe(within(form).getByRole("tooltip").id);
  fireEvent.blur(send);

  fireEvent.change(composer, { target: { value: "" } });
  click(t("chatStop"));
  await waitFor(() => expect(writes.map(write => write.path)).toEqual(["/api/chats/chat-1/runs/run-busy/stop"]));
});

test("ChatDetailPage busy send defaults to steer when steerable, allows switching to queue, and queues when not steerable", async () => {
  let activeRun = wireRun({ id: "run-busy", status: "running", steerable: true });
  const { writes, client } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method, body) => {
    if (path === "/api/chats/chat-1" && method === "GET") {
      return Response.json({
        chat: wireChat(),
        messages: [wireMessage()],
        active_run: activeRun,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path.endsWith("/events")) {
      return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    }
    if (path === "/api/chats/chat-1/messages" && method === "POST") {
      const payload = body as { body: string };
      return Response.json({
        message: wireMessage({ id: `msg-${writes.length}`, turn_seq: writes.length + 1, body: payload.body }),
        run: null,
        run_input: null,
      }, { status: 201 });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  const composer = await screen.findByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  const steerRadio = screen.getByRole("radio", { name: t("chatBusySteer") }) as HTMLInputElement;
  const queueRadio = screen.getByRole("radio", { name: t("chatBusyQueue") }) as HTMLInputElement;
  expect(steerRadio.checked).toBe(true);
  expect(composer.placeholder).toBe("插话到当前运行…");

  // IME confirmation and Shift+Enter leave the draft for the next plain Enter.
  fireEvent.change(composer, { target: { value: "请顺便检查 lint" } });
  fireEvent.keyDown(composer, { key: "Enter", isComposing: true });
  fireEvent.keyDown(composer, { key: "Enter", keyCode: 229 });
  expect(fireEvent.keyDown(composer, { key: "Enter", shiftKey: true })).toBe(true);
  expect(writes).toHaveLength(0);
  fireEvent.keyDown(composer, { key: "Enter" });

  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]?.body).toMatchObject({
    body: "请顺便检查 lint",
    busy_action: "steer",
    target_run_id: "run-busy",
  });
  expect(typeof (writes[0]?.body as { client_op_id?: unknown }).client_op_id).toBe("string");

  // Switch to queue while steerable.
  fireEvent.click(queueRadio);
  expect(composer.placeholder).toBe("排队发送（当前回复结束后开始）…");
  fireEvent.change(composer, { target: { value: "下一轮做测试" } });
  click(t("chatSend"));

  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]?.body).toMatchObject({
    body: "下一轮做测试",
    busy_action: "queue",
  });
  expect((writes[1]?.body as { target_run_id?: unknown }).target_run_id).toBeUndefined();

  // Transition to non-steerable starting run.
  activeRun = wireRun({ id: "run-starting", status: "claimed", steerable: false });
  act(() => {
    applyRealtimeEvents(client, workspace.id, [{
      type: "run:changed",
      workspace_id: workspace.id,
      actor: null,
      payload: { id: "run-starting", scope: "chat", chat_id: "chat-1" },
    }]);
  });

  expect(await screen.findByText(t("chatBusyStartingHint"))).toBeTruthy();
  expect(screen.queryByRole("radiogroup")).toBeNull();
  fireEvent.change(composer, { target: { value: "启动时排队发送" } });
  click(t("chatSend"));

  await waitFor(() => expect(writes).toHaveLength(3));
  expect(writes[2]?.body).toMatchObject({
    body: "启动时排队发送",
    busy_action: "queue",
  });
  expect((writes[2]?.body as { target_run_id?: unknown }).target_run_id).toBeUndefined();

  activeRun = wireRun({ id: "run-next", status: "running", steerable: true });
  await act(async () => {
    await client.invalidateQueries({ queryKey: workKeys.chat(workspace.id, "chat-1") });
  });
  expect((await screen.findByRole("radio", { name: t("chatBusyQueue") }) as HTMLInputElement).checked).toBe(true);
  fireEvent.click(screen.getByRole("radio", { name: t("chatBusySteer") }));
});

test("ChatDetailPage shows read-only banners for archived chat (with restore) and archived agent", async () => {
  let chatState = wireChat({ archived_at: laterTime });
  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") {
      return Response.json({
        chat: chatState,
        messages: [wireMessage({ body: "历史记录仍可见" })],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/chats/chat-1/restore" && method === "POST") {
      chatState = wireChat({ archived_at: null });
      return Response.json({ chat: chatState });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(await screen.findByText(t("chatArchivedBanner"))).toBeTruthy();
  const composer = screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  expect(composer.disabled).toBe(true);

  const restoreButtons = screen.getAllByRole("button", { name: t("chatRestore") });
  fireEvent.click(restoreButtons[restoreButtons.length - 1]!);
  await waitFor(() => expect(writes).toEqual([{ path: "/api/chats/chat-1/restore", method: "POST", body: undefined }]));
  await waitFor(() => expect(composer.disabled).toBe(false));
});

test("ChatDetailPage disables composer with archived-agent banner while preserving history", async () => {
  mountSettings(<ChatDetailPage id="chat-retired" />, path => {
    if (path === "/api/chats/chat-retired") {
      return Response.json({
        chat: wireChat({ id: "chat-retired", agent_id: retiredBoundAgent.id, title: "旧对话" }),
        messages: [wireMessage({ chat_id: "chat-retired", body: "归档智能体的历史消息" })],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [retiredBoundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(await screen.findByText("归档智能体的历史消息")).toBeTruthy();
  expect(screen.getByText(t("chatAgentArchivedBanner"))).toBeTruthy();
  expect((screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: t("chatSend") }) as HTMLButtonElement).disabled).toBe(true);
});

test("ChatDetailPage delete flow navigates back to chats list only after server confirmation", async () => {
  let resolveDelete: ((response: Response) => void) | undefined;
  const chatDraftStorage = createMemoryStorage();
  const scope = { userId: me.user.id, workspaceId: workspace.id, chatId: "chat-1" };
  createChatDraftStore(chatDraftStorage, scope).getState().setDraft("即将清理的草稿");

  const { navigation, writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") {
      return Response.json({
        chat: wireChat(),
        messages: [],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/chats/chat-1" && method === "DELETE") {
      return new Promise<Response>(resolve => {
        resolveDelete = resolve;
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  }, "owner", { chatDraftStorage });

  await screen.findByRole("heading", { name: "排查构建失败" });
  click(t("chatMoreActions"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("chatDelete") }));

  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText(t("chatDeleteWarning"))).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: t("chatConfirmDelete") }));

  await waitFor(() => expect(writes).toEqual([{ path: "/api/chats/chat-1", method: "DELETE", body: undefined }]));
  expect(navigation.push).not.toHaveBeenCalled();

  await act(async () => {
    resolveDelete?.(new Response(null, { status: 204 }));
  });

  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(paths.chats(workspace.slug)));
  expect(chatDraftStorage.getItem(chatDraftStorageKey(scope))).toBeNull();
});

test("recovered draft persists before ACK, survives remount reload, and skips ACK when storage fails", async () => {
  const sharedStorage = createMemoryStorage();
  let detailState = {
    chat: wireChat(),
    messages: [wireMessage()],
    active_run: wireRun({ id: "run-reload", status: "running", steerable: true }) as ReturnType<typeof wireRun> | null,
    queued_runs: [] as ReturnType<typeof wireRun>[],
    pending_draft_recovery: null as { run_id: string; body: string } | null,
  };

  let releaseStop = () => {};
  const stopReleased = new Promise<void>(resolve => { releaseStop = resolve; });
  const responder = async (path: string, method: string) => {
    if (path === "/api/chats/chat-1" && method === "GET") return Response.json(detailState);
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path === "/api/chats/chat-1/runs/run-reload/stop" && method === "POST") {
      await stopReleased;
      detailState = {
        ...detailState,
        messages: [],
        active_run: null,
        pending_draft_recovery: { run_id: "run-reload", body: "已停止的原消息" },
      };
      return Response.json({
        run: wireRun({ id: "run-reload", status: "cancelled" }),
        restored_draft: "已停止的原消息",
      });
    }
    if (path === "/api/chats/chat-1/draft-recovery/ack" && method === "POST") {
      detailState = { ...detailState, pending_draft_recovery: null };
      return new Response(null, { status: 204 });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  };

  const firstMount = mountSettings(<ChatDetailPage id="chat-1" />, responder, "owner", {
    chatDraftStorage: sharedStorage,
  });
  const composer = await screen.findByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  click(t("chatStop"));
  fireEvent.change(composer, { target: { value: "新写的补充" } });
  releaseStop();

  await waitFor(() => expect(composer.value).toBe("已停止的原消息\n\n新写的补充"));
  await waitFor(() => {
    expect(firstMount.writes.filter(w => w.path === "/api/chats/chat-1/draft-recovery/ack")).toHaveLength(1);
  });
  firstMount.unmount();

  // Simulate full page reload with fresh provider/store reading the same storage after server ACK cleared recovery.
  mountSettings(<ChatDetailPage id="chat-1" />, responder, "owner", {
    chatDraftStorage: sharedStorage,
  });
  const reloadedComposer = await screen.findByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  expect(reloadedComposer.value).toBe("已停止的原消息\n\n新写的补充");

  // Failing storage must NOT call ACK so the server retains pending_draft_recovery.
  const failingStorage: StorageAdapter = {
    getItem: () => null,
    setItem: vi.fn(() => { throw new Error("QuotaExceededError"); }),
    removeItem: vi.fn(),
  };
  const { writes: failingWrites } = mountSettings(<ChatDetailPage id="chat-2" />, (path, method) => {
    if (path === "/api/chats/chat-2" && method === "GET") {
      return Response.json({
        chat: wireChat({ id: "chat-2" }),
        messages: [],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: { run_id: "run-keep", body: "服务端备份草稿" },
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  }, "owner", { chatDraftStorage: failingStorage });

  expect(await screen.findByText(t("chatDraftPersistFailed"))).toBeTruthy();
  expect(failingWrites.filter(w => w.path.endsWith("/draft-recovery/ack"))).toHaveLength(0);
});

test("persistent ACK failure stops after bounded retries and renders a manual retry notice", async () => {
  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") {
      return Response.json({
        chat: wireChat(),
        messages: [],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: { run_id: "run-ack-fail", body: "待确认草稿" },
      });
    }
    if (path === "/api/chats/chat-1/draft-recovery/ack" && method === "POST") {
      return failure("internal", 500);
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(await screen.findByRole("button", { name: t("chatDraftAckRetry") })).toBeTruthy();
  await act(async () => {
    await new Promise(resolve => setTimeout(resolve, 30));
  });
  const ackCalls = writes.filter(entry => entry.path === "/api/chats/chat-1/draft-recovery/ack");
  // Initial attempt + max 1 bounded auto-retry = 2 total, never looping.
  expect(ackCalls).toHaveLength(2);
});

test("gates chat creation and plaintext send while runtime or owner lookup is pending or failed, and distinguishes unbound agents", async () => {
  let resolveRuntimes: ((response: Response) => void) | undefined;
  mountSettings(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, path => {
    if (path === "/api/chats") return Response.json({ chats: [], next_cursor: null });
    if (path === "/api/agents") return Response.json({ agents: [boundAgent, activeAgent] });
    if (path === "/api/runtimes") {
      return new Promise<Response>(resolve => { resolveRuntimes = resolve; });
    }
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  click(t("chatNew"));
  click(t("chatQuickPickerAdvanced"));
  const dialog = await screen.findByRole("dialog");
  await within(dialog).findByText("Coder Bot");
  const submitButton = within(dialog).getByRole("button", { name: t("chatCreateSubmit") }) as HTMLButtonElement;
  expect(submitButton.disabled).toBe(true);
  expect(within(dialog).getByText(t("chatExecutorGateLoading"))).toBeTruthy();

  // Selecting the unbound agent immediately allows creating a chat without waiting on runtime lookup.
  fireEvent.click(within(dialog).getByRole("radio", { name: /Dispatch Bot/ }));
  expect(submitButton.disabled).toBe(false);
  expect(within(dialog).getByText(t("chatPrivacyNoticeNoRuntime"))).toBeTruthy();

  // Switch back to bound agent and fail runtime lookup -> stays gated with error hint.
  fireEvent.click(within(dialog).getByRole("radio", { name: /Coder Bot/ }));
  expect(submitButton.disabled).toBe(true);
  await act(async () => {
    resolveRuntimes?.(failure("internal", 500));
  });
  await waitFor(() => {
    expect(within(dialog).getByText(t("chatExecutorGateFailed"))).toBeTruthy();
    expect(submitButton.disabled).toBe(true);
  });

  // In ChatDetailPage, failed runtime lookup disables Send and blocks Cmd+Enter.
  const detail = mountSettings(<ChatDetailPage id="chat-gated" />, (path, method) => {
    if (path === "/api/chats/chat-gated" && method === "GET") {
      return Response.json({
        chat: wireChat({ id: "chat-gated" }),
        messages: [],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return failure("internal", 500);
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });
  const sendButtons = await screen.findAllByRole("button", { name: t("chatSend") });
  const sendButton = sendButtons[sendButtons.length - 1] as HTMLButtonElement;
  await waitFor(() => expect(sendButton.disabled).toBe(true));
  const composer = screen.getByLabelText(t("chatComposerLabel"));
  fireEvent.change(composer, { target: { value: "机密内容" } });
  fireEvent.keyDown(composer, { key: "Enter", metaKey: true });
  expect(detail.writes).toHaveLength(0);
});

test("ChatsPage loads older chats with nextCursor and ChatDetailPage loads earlier turns without losing live turns", async () => {
  const page1Chat = wireChat({ id: "chat-p1", title: "第一页对话" });
  const page2Chat = wireChat({ id: "chat-p2", title: "第二页对话" });

  const listMount = mountSettings(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, (path, _method, _body, search) => {
    if (path === "/api/chats") {
      if (search.get("cursor") === "cur-2") {
        return Response.json({ chats: [page1Chat, page2Chat], next_cursor: null });
      }
      return Response.json({ chats: [page1Chat], next_cursor: "cur-2" });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(await screen.findByRole("link", { name: "第一页对话" })).toBeTruthy();
  click(t("chatLoadMore"));
  expect(await screen.findByRole("link", { name: "第二页对话" })).toBeTruthy();
  expect(screen.getAllByRole("link", { name: "第一页对话" })).toHaveLength(1);
  expect(screen.queryByRole("button", { name: t("chatLoadMore") })).toBeNull();
  listMount.unmount();

  const recentMessages = Array.from({ length: 100 }, (_, idx) =>
    wireMessage({ id: `m-${idx + 5}`, turn_seq: idx + 5, body: `消息 #${idx + 5}` }),
  );
  const olderMessages = [
    wireMessage({ id: "m-3", turn_seq: 3, body: "更早消息 #3" }),
    wireMessage({ id: "m-4", turn_seq: 4, body: "更早消息 #4" }),
  ];

  const { fetch } = mountSettings(<ChatDetailPage id="chat-1" />, (path, _method, _body, search) => {
    if (path === "/api/chats/chat-1") {
      if (search.get("before_turn_seq") === "5") {
        return Response.json({
          chat: wireChat(),
          messages: olderMessages,
          active_run: null,
          queued_runs: [],
          pending_draft_recovery: null,
        });
      }
      return Response.json({
        chat: wireChat(),
        messages: recentMessages,
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(await screen.findByText("消息 #104")).toBeTruthy();
  click(t("chatLoadEarlier"));
  expect(await screen.findByText("更早消息 #3")).toBeTruthy();
  expect(screen.getByText("更早消息 #4")).toBeTruthy();
  expect(screen.getByText("消息 #104")).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("chatLoadEarlier") })).toBeNull();
  expect(fetch.mock.calls.some(([url]) => new URL(String(url)).searchParams.get("before_turn_seq") === "5")).toBe(true);
});

test("a queued message shows only in the queued bar until its turn starts, then in the conversation after the reply before it", async () => {
  let detailState = {
    chat: wireChat({ next_turn_seq: 3 }),
    messages: [
      wireMessage({ id: "m-live", turn_seq: 1, run_id: "run-live", body: "先检查构建" }),
      wireMessage({ id: "m-queued", turn_seq: 2, run_id: "run-q1", body: "然后补上测试" }),
    ],
    active_run: wireRun({ id: "run-live" }) as ReturnType<typeof wireRun> | null,
    queued_runs: [wireRun({ id: "run-q1", status: "queued", steerable: false })],
    pending_draft_recovery: null,
  };
  const { client } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") return Response.json(detailState);
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  const transcript = await screen.findByRole("region", { name: t("chatMessagesLabel") });
  const queue = await screen.findByRole("region", { name: t("chatQueuedCount", { count: 1 }) });
  expect(within(queue).getByText("然后补上测试")).toBeTruthy();
  expect(within(transcript).getByText("先检查构建")).toBeTruthy();
  expect(within(transcript).queryByText("然后补上测试")).toBeNull();

  detailState = {
    ...detailState,
    messages: [
      ...detailState.messages,
      wireMessage({ id: "m-reply", turn_seq: 1, role: "assistant", author_type: "agent", author_id: boundAgent.id, run_id: "run-live", body: "构建已修好" }),
    ],
    active_run: wireRun({ id: "run-q1" }),
    queued_runs: [],
  };
  await act(async () => { await client.invalidateQueries({ queryKey: workKeys.chat(workspace.id, "chat-1") }); });
  const sent = await within(transcript).findByText("然后补上测试");
  expect(screen.queryByRole("region", { name: t("chatQueuedCount", { count: 1 }) })).toBeNull();
  const reply = within(transcript).getByText("构建已修好");
  expect(reply.compareDocumentPosition(sent) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

test("a chat whose agent has no runtime keeps its waiting messages in the conversation", async () => {
  mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") {
      return Response.json({
        chat: wireChat({ agent_id: activeAgent.id }),
        messages: [wireMessage({ id: "m-waiting", run_id: "run-q1", body: "整理一下发布条件" })],
        active_run: null,
        queued_runs: [wireRun({ id: "run-q1", status: "queued", runtime_id: null, steerable: false })],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  const transcript = await screen.findByRole("region", { name: t("chatMessagesLabel") });
  expect(await within(transcript).findByText("整理一下发布条件")).toBeTruthy();
  expect(within(transcript).getByRole("button", { name: t("chatIssueCreate") })).toBeTruthy();
});

test("queued chat turns render individual edit buttons that recover draft even when activeRun is null", async () => {
  let detailState = {
    chat: wireChat(),
    messages: [
      wireMessage({ id: "m-q1", turn_seq: 1, run_id: "run-q1", body: "离线排队第一条" }),
      wireMessage({ id: "m-q2", turn_seq: 2, run_id: "run-q2", body: "离线排队第二条" }),
    ],
    active_run: null,
    queued_runs: [
      wireRun({ id: "run-q1", status: "queued", steerable: false }),
      wireRun({ id: "run-q2", status: "queued", steerable: false }),
    ],
    pending_draft_recovery: null as { run_id: string; body: string } | null,
  };

  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") return Response.json(detailState);
    if (path === "/api/chats/chat-1/runs/run-q2/stop" && method === "POST") {
      detailState = {
        ...detailState,
        messages: [detailState.messages[0]!],
        queued_runs: [detailState.queued_runs[0]!],
        pending_draft_recovery: { run_id: "run-q2", body: "离线排队第二条" },
      };
      return Response.json({
        run: wireRun({ id: "run-q2", status: "cancelled" }),
        restored_draft: "离线排队第二条",
      });
    }
    if (path === "/api/chats/chat-1/draft-recovery/ack" && method === "POST") {
      detailState = { ...detailState, pending_draft_recovery: null };
      return new Response(null, { status: 204 });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  const stopButtons = await screen.findAllByRole("button", { name: "编辑排队消息" });
  expect(stopButtons).toHaveLength(2);
  fireEvent.click(stopButtons[1]!);

  const composer = screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  await waitFor(() => expect(composer.value).toBe("离线排队第二条"));
  await waitFor(() => {
    expect(writes).toEqual([
      { path: "/api/chats/chat-1/runs/run-q2/stop", method: "POST", body: { queued_action: "edit" } },
      { path: "/api/chats/chat-1/draft-recovery/ack", method: "POST", body: { run_id: "run-q2" } },
    ]);
  });
});

test.each([
  { type: "issue", ref: "ACM-42", label: "ACM-42 Fix login" },
  { type: "project", ref: "page-project", label: "Release planning" },
] as const)("attaches the current $type as a real mention only on send", async ({ type, ref, label }) => {
  const issue = {
    id: "page-issue", number: 42, identifier: "ACM-42", title: "Fix login", description: "",
    status_key: "todo", priority: "medium", position: 1, project_id: null, parent_id: null,
    assignee: null, creator: { type: "member", id: "alice" }, labels: [], revision: 1,
    start_date: null, due_date: null, sub_issue_count: 0, sub_issue_done_count: 0,
    created_at: time, updated_at: time,
  };
  const project = {
    id: "page-project", name: "Release planning", description: "", icon: "", status: "in_progress", priority: "high",
    lead: null, start_date: null, target_date: null, workflow_id: "flow", uses_default: true,
    creator: { type: "member", id: "alice" }, created_at: time, updated_at: time,
    progress: { done: 0, total: 1, cancelled: 0, percent: 0 },
  };
  const respond = chatRouteResponder(emptyDetail);
  const { writes } = mountChatRoute(
    <ChatDetailPage id="chat-1" />,
    type === "issue" ? paths.issue(workspace.slug, ref) : paths.project(workspace.slug, ref),
    (path, method) => {
      if (path === `/api/issues/${issue.identifier}`) return Response.json(issue);
      if (path === `/api/projects/${project.id}`) return Response.json(project);
      if (path === "/api/chats/chat-1/messages" && method === "POST") {
        return Response.json({ message: wireMessage({ body: "Review the page" }), run: null, run_input: null }, { status: 201 });
      }
      return respond(path, method);
    },
  );
  const add = await screen.findByRole("button", { name: `把当前页加为上下文：${label}` });
  fill(t("chatComposerLabel"), "Review the page");
  fireEvent.click(add);
  expect(screen.getByLabelText(t("chatComposerLabel"))).toHaveProperty("value", "Review the page");
  click(t("chatSend"));
  const id = type === "issue" ? issue.id : project.id;
  await waitFor(() => expect(writes[0]?.body).toMatchObject({
    body: `[@${label}](mention://${type}/${id})\n\nReview the page`,
  }));
  await screen.findByRole("button", { name: `把当前页加为上下文：${label}` });
});

test("the pinned queue offers confirmed send-now for its head and delete keeps the draft", async () => {
  let detail = {
    chat: wireChat(),
    messages: [
      wireMessage({ id: "m-q1", turn_seq: 1, run_id: "run-q1", wakeup_id: "wk-queued", body: "[Follow-up Wakeup] internal instructions" }),
      wireMessage({ id: "m-q2", turn_seq: 2, run_id: "run-q2", body: "待删除消息" }),
    ],
    active_run: wireRun({ id: "run-live", status: "running" }) as ReturnType<typeof wireRun> | null,
    queued_runs: [
      wireRun({ id: "run-q1", status: "queued" }),
      wireRun({ id: "run-q2", status: "queued" }),
    ],
    pending_draft_recovery: null,
  };
  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") return Response.json(detail);
    if (path === "/api/chats/chat-1/wakeups") return Response.json({ wakeups: [{
      id: "wk-queued", workspace_id: workspace.id, chat_id: "chat-1", agent_id: boundAgent.id, kind: "condition",
      condition: { type: "children_done", issue_identifier: "BAT-12" },
      status: "fired", prompt: "Check BAT-12", fire_at: laterTime, created_at: time, updated_at: time,
    }] });
    if (path === "/api/chats/chat-1/runs/run-live/events") {
      return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    }
    if (path === "/api/chats/chat-1/runs/run-live/stop" && method === "POST") {
      detail = { ...detail, active_run: null };
      return Response.json({ run: wireRun({ id: "run-live", status: "cancelled" }), restored_draft: null });
    }
    if (path === "/api/chats/chat-1/runs/run-q2/stop" && method === "POST") {
      detail = { ...detail, messages: detail.messages.slice(0, 1), queued_runs: detail.queued_runs.slice(0, 1) };
      return Response.json({ run: wireRun({ id: "run-q2", status: "cancelled" }), restored_draft: null });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  const queue = await screen.findByRole("region", { name: t("chatQueuedCount", { count: 2 }) });
  const composer = screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  expect(queue.parentElement).toBe(composer.closest("section")?.parentElement);
  expect(queue.compareDocumentPosition(composer) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  const [first, second] = within(queue).getAllByRole("listitem");
  expect(await within(first!).findByText(t("chatQueuedWakeup"))).toBeTruthy();
  expect(within(first!).getByText(new RegExp(t("wakeupDescriptionChildren", { issue: "BAT-12" }), "u"))).toBeTruthy();
  expect(within(first!).queryByText(/internal instructions/u)).toBeNull();
  expect(within(first!).getByRole("button", { name: t("chatQueuedEditLabel") })).toHaveProperty("disabled", true);
  expect(within(second!).queryByRole("button", { name: "立即发送" })).toBeNull();
  fireEvent.click(within(first!).getByRole("button", { name: "立即发送" }));
  const confirm = await screen.findByRole("dialog");
  expect(writes).toEqual([]);
  fireEvent.click(within(confirm).getByRole("button", { name: t("cancel") }));
  expect(writes).toEqual([]);
  fireEvent.click(within(first!).getByRole("button", { name: "立即发送" }));
  fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "立即发送" }));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/chats/chat-1/runs/run-live/stop", method: "POST", body: undefined },
  ]));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  fill(t("chatComposerLabel"), "保留当前草稿");
  fireEvent.click(within(second!).getByRole("button", { name: "删除排队消息" }));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/chats/chat-1/runs/run-live/stop", method: "POST", body: undefined },
    { path: "/api/chats/chat-1/runs/run-q2/stop", method: "POST", body: { queued_action: "delete" } },
  ]));
  await screen.findByRole("region", { name: t("chatQueuedCount", { count: 1 }) });
  expect(composer.value).toBe("保留当前草稿");
});

test("a queued message whose executor is offline says so next to the message", async () => {
  const detail = {
    chat: wireChat(),
    messages: [
      wireMessage({ id: "m-q1", turn_seq: 1, run_id: "run-q1", body: "等执行端的消息" }),
      wireMessage({ id: "m-q2", turn_seq: 2, run_id: "run-q2", body: "等并发的消息" }),
    ],
    active_run: null,
    queued_runs: [
      wireRun({ id: "run-q1", status: "queued", wait_reason: "runtime_offline" }),
      wireRun({ id: "run-q2", status: "queued", wait_reason: "agent_at_capacity" }),
    ],
    pending_draft_recovery: null,
  };
  mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1" && method === "GET") return Response.json(detail);
    if (path === "/api/chats/chat-1/wakeups") return Response.json({ wakeups: [] });
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });
  const queue = await screen.findByRole("region", { name: t("chatQueuedCount", { count: 2 }) });
  const [offline, other] = within(queue).getAllByRole("listitem");
  expect(within(offline!).getByText(t("runWaitRuntimeOffline"))).toBeTruthy();
  expect(within(other!).queryByText(t("runWaitRuntimeOffline"))).toBeNull();
});

test("409 busy conflict refreshes chat detail, preserves draft and client_op_id, only offers steer when running+steerable, and rotates op_id on edit A->B->A", async () => {
  let activeRun: ReturnType<typeof wireRun> | null = null;
  let sendAttempts = 0;

  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method, body) => {
    if (path === "/api/chats/chat-1" && method === "GET") {
      return Response.json({
        chat: wireChat(),
        messages: [wireMessage()],
        active_run: activeRun,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path.endsWith("/events")) {
      return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    }
    if (path === "/api/chats/chat-1/messages" && method === "POST") {
      sendAttempts += 1;
      if (sendAttempts === 1) {
        // Server now has a claimed run (even with steerable=true, claimed must NOT offer steer!).
        activeRun = wireRun({ id: "run-claimed", status: "claimed", steerable: true });
        return failure("busy_runs_require_action", 409, {
          details: {
            busy_recipients: [{
              agent_id: boundAgent.id,
              agent_name: boundAgent.name,
              run_id: "run-claimed",
              status: "claimed",
              steerable: false,
            }],
          },
        });
      }
      if (sendAttempts === 2) {
        // Now running & steerable!
        activeRun = wireRun({ id: "run-running", status: "running", steerable: true });
        return failure("busy_run_state_changed", 409, {
          details: {
            busy_recipients: [{
              agent_id: boundAgent.id,
              agent_name: boundAgent.name,
              run_id: "run-running",
              status: "running",
              steerable: true,
            }],
          },
        });
      }
      return Response.json({
        message: wireMessage({ id: `msg-${sendAttempts}`, turn_seq: sendAttempts + 1, body: (body as { body: string }).body }),
        run: null,
        run_input: null,
      }, { status: 201 });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  const composer = await screen.findByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  fireEvent.change(composer, { target: { value: "消息 A" } });
  click(t("chatSend"));

  // After 409 conflict, chat detail refreshed, draft preserved, and claimed run does NOT offer steer radio.
  expect(await screen.findByText(t("chatErrorBusyRequiresAction"))).toBeTruthy();
  expect(await screen.findByText(t("chatBusyStartingHint"))).toBeTruthy();
  expect(screen.queryByRole("radiogroup")).toBeNull();
  expect(composer.value).toBe("消息 A");

  // Retry unchanged: preserves exact same client_op_id and sends busy_action: queue.
  click(t("chatSend"));
  expect(await screen.findByRole("radiogroup", { name: t("chatBusyModeLabel") })).toBeTruthy();
  expect(writes).toHaveLength(2);
  const firstOpId = (writes[0]?.body as { client_op_id?: string }).client_op_id;
  const secondOpId = (writes[1]?.body as { client_op_id?: string }).client_op_id;
  expect(secondOpId).toBe(firstOpId);
  expect(writes[1]?.body).toMatchObject({ body: "消息 A", busy_action: "queue", client_op_id: firstOpId });

  // Edit A -> B -> A must rotate client_op_id!
  fireEvent.change(composer, { target: { value: "消息 B" } });
  fireEvent.change(composer, { target: { value: "消息 A" } });
  click(t("chatSend"));

  await waitFor(() => expect(writes).toHaveLength(3));
  const thirdOpId = (writes[2]?.body as { client_op_id?: string }).client_op_id;
  expect(thirdOpId).not.toBe(firstOpId);
  expect(writes[2]?.body).toMatchObject({
    body: "消息 A",
    busy_action: "steer",
    target_run_id: "run-running",
    client_op_id: thirdOpId,
  });
});

test("hides stale transcript and composer immediately when a deleted chat returns 404 on refetch", async () => {
  let deletedOnServer = false;
  const { client } = mountSettings(<ChatDetailPage id="chat-1" />, path => {
    if (path === "/api/chats/chat-1") {
      if (deletedOnServer) return failure("not_found", 404);
      return Response.json({
        chat: wireChat(),
        messages: [wireMessage({ body: "即将失效的私密消息" })],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/agents") return Response.json({ agents: [boundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(await screen.findByText("即将失效的私密消息")).toBeTruthy();
  expect(screen.getByLabelText(t("chatComposerLabel"))).toBeTruthy();

  deletedOnServer = true;
  act(() => {
    applyRealtimeEvents(client, workspace.id, [{
      type: "chat:deleted",
      workspace_id: workspace.id,
      actor: null,
      payload: { id: "chat-1" },
    }]);
  });

  expect(await screen.findByText(t("chatNotFound"))).toBeTruthy();
  expect(screen.queryByText("即将失效的私密消息")).toBeNull();
  expect(screen.queryByLabelText(t("chatComposerLabel"))).toBeNull();
});

function chatRouteResponder(detail: Record<string, unknown>, agents: unknown[] = [boundAgent]) {
  return (path: string, method: string) => {
    if (path === "/api/chats" && method === "GET") {
      return Response.json({ chats: [wireChat(), wireChat({ id: "chat-2", title: "第二个对话" })], next_cursor: null });
    }
    if (path === "/api/chats/chat-1" && method === "GET") return Response.json(detail);
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path === "/api/agents") return Response.json({ agents });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  };
}

const emptyDetail = {
  chat: wireChat(),
  messages: [],
  active_run: null,
  queued_runs: [],
  pending_draft_recovery: null,
};

test("the sidebar picker starts a chat with an active agent in one click", async () => {
  const { writes, navigation } = mountSettings(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, (path, method) => {
    if (path === "/api/chats" && method === "GET") return Response.json({ chats: [], next_cursor: null });
    if (path === "/api/chats" && method === "POST") {
      return Response.json({ chat: wireChat({ id: "chat-launch", title: "" }) }, { status: 201 });
    }
    if (path === "/api/agents") return Response.json({ agents: [{ ...boundAgent, model: "auto/flash" }, retiredBoundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });

  expect(screen.getByText(t("chatSelectPrompt"))).toBeTruthy();
  click(t("chatNew"));
  const start = await screen.findByRole("button", { name: /Coder Bot/ });
  await waitFor(() => expect(start).toHaveProperty("disabled", false));
  expect(screen.queryByRole("button", { name: /Old Bot/ })).toBeNull();
  fireEvent.click(start);
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(paths.chat(workspace.slug, "chat-launch")));
  expect(writes).toEqual([{ path: "/api/chats", method: "POST", body: { agent_id: boundAgent.id } }]);
});

test("the chats pane stays a calm empty state without active agents", async () => {
  mountSettings(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, path => {
    if (path === "/api/chats") return Response.json({ chats: [], next_cursor: null });
    if (path === "/api/agents") return Response.json({ agents: [retiredBoundAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });
  expect(await screen.findByText(t("chatsEmpty"))).toBeTruthy();
  expect(screen.getByText(t("chatSelectPrompt"))).toBeTruthy();
  expect(screen.queryByText(t("chatLaunchpadAgentsLabel"))).toBeNull();
});

test("the workbench shows the list beside the selected chat and keeps a single pane on narrow screens", async () => {
  const selected = mountChatRoute(
    <ChatsWorkbench><ChatDetailPage id="chat-1" /></ChatsWorkbench>,
    paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder(emptyDetail),
  );
  const list = await screen.findByRole("region", { name: t("chatListLabel") });
  const current = await within(list).findByRole("link", { name: "排查构建失败" });
  expect(current.getAttribute("aria-current")).toBe("page");
  expect(within(list).getByRole("link", { name: "第二个对话" }).hasAttribute("aria-current")).toBe(false);
  expect(await screen.findByRole("heading", { name: "排查构建失败" })).toBeTruthy();
  // Narrow screens show only the detail, with a way back to the list.
  expect(list.className).toContain("max-md:hidden");
  const back = screen.getByRole("link", { name: t("chatBackToList") });
  expect(back.getAttribute("href")).toBe(paths.chats(workspace.slug));
  expect(back.closest(".md\\:hidden")).toBeTruthy();
  // A back arrow stands in for the words, which stay its accessible name.
  expect(back.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
  expect(within(back).getByText(t("chatBackToList")).className).toContain("sr-only");
  selected.unmount();

  mountChatRoute(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, paths.chats(workspace.slug), chatRouteResponder(emptyDetail));
  const fullList = await screen.findByRole("region", { name: t("chatListLabel") });
  expect(await within(fullList).findByRole("link", { name: "排查构建失败" })).toBeTruthy();
  expect(fullList.className).not.toContain("max-md:hidden");
  expect(screen.getByText(t("chatSelectPrompt")).closest(".max-md\\:hidden")).toBeTruthy();
});

test("an empty chat greets with the agent's own description and no sentence that repeats the title", async () => {
  const first = mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), chatRouteResponder(emptyDetail));
  const heading = await screen.findByRole("heading", { name: t("chatWelcomeTitle", { agent: "Coder Bot" }) });
  expect(within(heading.parentElement!).getByText("Handles code reviews")).toBeTruthy();
  first.unmount();

  mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder(emptyDetail, [{ ...boundAgent, description: "" }]));
  const bare = await screen.findByRole("heading", { name: t("chatWelcomeTitle", { agent: "Coder Bot" }) });
  expect(bare.parentElement!.querySelector("p")).toBeNull();
});

test("welcome starters fill and focus the composer", async () => {
  const { writes } = mountChatRoute(
    <ChatDetailPage id="chat-1" />,
    paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder(emptyDetail, [{ ...boundAgent, model: "auto/flash" }]),
  );
  expect(await screen.findByRole("heading", { name: t("chatWelcomeTitle", { agent: "Coder Bot" }) })).toBeTruthy();
  const suggestions = await screen.findByRole("group", { name: t("chatSuggestionsLabel") });
  expect(screen.queryByText(/这个工作区的总控。你不用记住/u)).toBeNull();
  fireEvent.click(within(suggestions).getByRole("button", { name: t("chatSuggestionPlan") }));
  const composer = screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  expect(composer.value).toBe(t("chatSuggestionPlan"));
  expect(document.activeElement).toBe(composer);
  expect(writes).toEqual([]);
});

test("selecting part of an agent reply quotes it after the draft without sending", async () => {
  const { writes } = mountChatRoute(
    <ChatDetailPage id="chat-1" />,
    paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder({
      ...emptyDetail,
      messages: [
        wireMessage({ id: "m1", body: "构建为什么失败？" }),
        wireMessage({ id: "m2", role: "assistant", author_type: "agent", author_id: boundAgent.id, body: "缓存目录不可写，@alice 请检查权限。" }),
      ],
    }),
  );
  const replyText = await screen.findByText("缓存目录不可写，@alice 请检查权限。");
  const question = screen.getByText("构建为什么失败？");
  const composer = screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement;
  fireEvent.change(composer, { target: { value: "补充一点" } });

  // A selection in the member's own message offers nothing.
  selectText(question.firstChild!, 0, 4);
  fireEvent.mouseUp(question);
  expect(screen.queryByRole("button", { name: t("chatQuoteSelection") })).toBeNull();

  selectText(replyText.firstChild!, 0, 18);
  fireEvent.mouseUp(replyText);
  fireEvent.click(await screen.findByRole("button", { name: t("chatQuoteSelection") }));

  expect(composer.value).toBe("补充一点\n\n> 缓存目录不可写，\\@alice 请检查\n\n");
  expect(document.activeElement).toBe(composer);
  expect(composer.selectionStart).toBe(composer.value.length);
  expect(screen.queryByRole("button", { name: t("chatQuoteSelection") })).toBeNull();
  expect(window.getSelection()?.isCollapsed ?? true).toBe(true);

  // A selection that runs past the reply, as a triple-click does, quotes only the reply's part.
  const range = document.createRange();
  range.setStart(replyText.firstChild!, 0);
  range.setEnd(composer, 0);
  window.getSelection()!.removeAllRanges();
  window.getSelection()!.addRange(range);
  fireEvent.mouseUp(replyText);
  fireEvent.click(await screen.findByRole("button", { name: t("chatQuoteSelection") }));
  expect(composer.value).toBe("补充一点\n\n> 缓存目录不可写，\\@alice 请检查\n\n> 缓存目录不可写，\\@alice 请检查权限。\n\n");
  expect(writes).toEqual([]);
});

function selectText(node: Node, start: number, end: number) {
  const range = document.createRange();
  range.setStart(node, start);
  range.setEnd(node, end);
  const selection = window.getSelection()!;
  selection.removeAllRanges();
  selection.addRange(range);
}

test("the unbound-agent hint sits beside the composer instead of the header", async () => {
  mountChatRoute(
    <ChatDetailPage id="chat-1" />,
    paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder({ ...emptyDetail, chat: wireChat({ agent_id: activeAgent.id }) }, [activeAgent]),
  );
  const hint = await screen.findByText(t("chatComposerUnboundHint"));
  const composer = screen.getByLabelText(t("chatComposerLabel"));
  expect(hint.closest("section")).toBe(composer.closest("section"));
  expect(screen.queryByText(t("chatExecutorNoRuntime"))).toBeNull();
  expect(screen.queryByText(t("chatPrivacyNoticeNoRuntime"))).toBeNull();
  expect(screen.getByRole("button", { name: t("chatSend") })).toHaveProperty("disabled", true);
});

test("only the in-progress turn shows elapsed time; past turns offer their time and a copy button", async () => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-11-27T01:00:05Z") });
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
  mountChatRoute(
    <ChatDetailPage id="chat-1" />,
    paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder({
      ...emptyDetail,
      messages: [
        wireMessage({ id: "m1", body: "第一条问题" }),
        wireMessage({ id: "m2", role: "assistant", author_type: "agent", author_id: boundAgent.id, body: "历史回复" }),
      ],
      active_run: wireRun({ id: "run-live", started_at: "2026-11-27T01:00:00Z" }),
      run_summaries: [{
        id: "run-1", status: "completed", trigger_kind: "chat", created_at: time,
        started_at: time, finished_at: laterTime, duration_ms: 101_000, tool_count: 2,
      }],
    }),
  );
  const elapsed = await screen.findByText(formatRunDuration(5_000));
  // The run has sent no event yet.
  expect(elapsed.closest("article")?.textContent).toContain(t("chatStreamStarting"));
  expect(screen.getAllByText(formatRunDuration(5_000))).toHaveLength(1);

  const reply = screen.getByText("历史回复").closest("article")!;
  expect(within(reply).getByText("用时 1m 41s 回复")).toBeTruthy();
  expect(reply.querySelector("time")?.textContent).toMatch(/^\d{2}:\d{2}$/u);
  expect(within(reply).getByText("2 步").closest("details")?.open).toBe(false);
  fireEvent.click(within(reply).getByRole("button", { name: t("chatCopyMessage") }));
  await waitFor(() => expect(writeText).toHaveBeenCalledExactlyOnceWith("历史回复"));
  expect(await within(reply).findByText(t("chatCopied"))).toBeTruthy();
  // The other past turn stays copyable; the live turn has no copy button.
  expect(screen.getAllByRole("button", { name: t("chatCopyMessage") })).toHaveLength(1);
  expect(within(elapsed.closest("article")!).queryByRole("button", { name: t("chatCopyMessage") })).toBeNull();
});

test("a running reply is one quiet line under its streamed text: the CLI mark, the status and the seconds", async () => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-11-27T01:00:07Z") });
  const respond = chatRouteResponder({
    ...emptyDetail,
    messages: [wireMessage({ id: "m1", body: "第一条问题" })],
    active_run: wireRun({ id: "run-live", started_at: "2026-11-27T01:00:00Z" }),
  });
  mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), (path, method, search) => {
    if (path === "/api/chats/chat-1/runs/run-live/events") {
      const events = [makeDeltaEvent("thinking", "先读日志"), makeDeltaEvent("message", "正在整理答案")];
      const after = Number(search.get("after_seq") ?? "0");
      return Response.json({
        events: events.slice(after).map((entry, idx) => ({ ...entry, seq: after + idx + 1 })),
        has_more: false,
        next_after_seq: events.length,
      });
    }
    return respond(path, method);
  });

  const text = await screen.findByText("正在整理答案");
  const turn = text.closest("article")!;
  const status = within(turn).getByRole("status");
  expect(status.textContent).toBe(t("chatStreamRunning"));
  // The header names the agent, so the turn itself carries no avatar or name.
  expect(within(turn).queryByText("Coder Bot")).toBeNull();
  const line = status.parentElement!;
  expect(line.querySelector('[data-cli-logo="pi"]')?.getAttribute("aria-hidden")).toBe("true");
  expect(within(line).getByText(formatRunDuration(7_000))).toBeTruthy();
  expect(within(line).getByRole("button", { name: t("runFullLog") })).toBeTruthy();
  // The line closes the turn, where the finished reply's meta line will be.
  expect(text.compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(line.nextElementSibling).toBeNull();
  expect(within(turn).getByText(t("chatStreamThinking")).closest("details")?.open).toBe(false);
});

test("a running reply says it is starting until the CLI sends its first event, then that it is thinking", async () => {
  let events: unknown[] = [];
  const respond = chatRouteResponder({
    ...emptyDetail,
    messages: [wireMessage({ id: "m1", body: "第一条问题" })],
    active_run: wireRun({ id: "run-live", started_at: "2026-11-27T01:00:00Z" }),
  });
  const { client } = mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), (path, method, search) => {
    if (path === "/api/chats/chat-1/runs/run-live/events") {
      const after = Number(search.get("after_seq") ?? "0");
      return Response.json({
        events: events.slice(after).map((entry, idx) => ({ ...(entry as object), seq: after + idx + 1 })),
        has_more: false,
        next_after_seq: events.length,
      });
    }
    return respond(path, method);
  });

  const status = await screen.findByText(t("chatStreamStarting"));
  expect(status.getAttribute("role")).toBe("status");

  events = [makeDeltaEvent("thinking", "先读日志")];
  await client.invalidateQueries();
  await waitFor(() => expect(status.textContent).toBe(t("chatStreamClaimed")));
});

test("a preselected agent missing from a stale agent list is not swapped for another agent", async () => {
  const fresh = { ...boundAgent, id: "agent-new", name: "Fresh Bot" };
  let agents = [boundAgent];
  const { writes, client } = mountSettings(<NewChatDialog initialAgentId={fresh.id} onClose={() => {}} />, path => {
    if (path === "/api/agents") return Response.json({ agents });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
    if (path === "/api/members") return Response.json({ members: memberList });
    return failure("unexpected", 500);
  });
  const dialog = await screen.findByRole("dialog");
  const stale = await within(dialog).findByRole("radio", { name: /Coder Bot/u });
  expect(stale).toHaveProperty("checked", false);
  click(t("chatCreateSubmit"));
  expect(writes).toEqual([]);

  agents = [boundAgent, fresh];
  await act(async () => { await client.invalidateQueries(); });
  expect(await within(dialog).findByRole("radio", { name: /Fresh Bot/u })).toHaveProperty("checked", true);
});

test("reconstructChatStream decodes canonical block, thinking, and paired tool events", () => {
  const stream = reconstructChatStream([
    { seq: 1, kind: "thinking", payload: { type: "block", text: "Inspect repo" }, createdAt: time },
    { seq: 2, kind: "tool_start", payload: { callId: "tu-1", name: "Bash", args: { command: "ls" } }, createdAt: time },
    { seq: 3, kind: "tool_end", payload: { callId: "tu-1", isError: false, result: "README.md" }, createdAt: laterTime },
    { seq: 4, kind: "message", payload: { type: "block", text: "Here is the summary." }, createdAt: laterTime },
  ]);
  expect(stream.thinking).toEqual(["Inspect repo"]);
  expect(stream.text).toBe("Here is the summary.");
  expect(stream.tools).toEqual([
    {
      id: "tu-1",
      seq: 2,
      name: "Bash",
      args: { command: "ls" },
      result: "README.md",
      start: time,
      end: laterTime,
      isError: false,
      truncated: false,
      redacted: false,
    },
  ]);
  expect(stream.errors).toEqual([]);
});

test("ChatMessageCard differentiates empty vs partial cancelled bubbles, hides Copy on empty bubbles, and links failed bubbles to run logs", async () => {
  mountChatRoute(
    <ChatDetailPage id="chat-1" />,
    paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder({
      ...emptyDetail,
      messages: [
        wireMessage({
          id: "m-stop-empty", turn_seq: 1, role: "assistant", author_type: "agent", author_id: boundAgent.id,
          body: "   ", status: "cancelled", run_id: "run-stop-empty",
        }),
        wireMessage({
          id: "m-stop-partial", turn_seq: 2, role: "assistant", author_type: "agent", author_id: boundAgent.id,
          body: "保留的部分正文", status: "cancelled", run_id: "run-stop-partial",
        }),
        wireMessage({
          id: "m-fail-empty", turn_seq: 3, role: "assistant", author_type: "agent", author_id: boundAgent.id,
          body: "", status: "failed", run_id: "run-fail-empty",
        }),
        wireMessage({
          id: "m-fail-body", turn_seq: 4, role: "assistant", author_type: "agent", author_id: boundAgent.id,
          body: "部分输出后报错", status: "failed", run_id: "run-fail-body",
        }),
      ],
    }),
  );

  const articles = await screen.findAllByRole("article");
  expect(articles).toHaveLength(4);
  const [emptyStopped, partialStopped, emptyFailed, bodyFailed] = articles.map(item => within(item));

  expect(emptyStopped!.getByText(t("chatMessageStopped"))).toBeTruthy();
  expect(emptyStopped!.queryByText(t("chatMessageCancelled"))).toBeNull();
  expect(emptyStopped!.getByText(t("chatMessageStoppedBeforeReply"))).toBeTruthy();
  expect(emptyStopped!.queryByRole("button", { name: t("chatCopyMessage") })).toBeNull();

  expect(partialStopped!.getByText(t("chatMessageCancelled"))).toBeTruthy();
  expect(partialStopped!.queryByText(t("chatMessageStoppedBeforeReply"))).toBeNull();
  expect(partialStopped!.getByRole("button", { name: t("chatCopyMessage") })).toBeTruthy();

  expect(emptyFailed!.getByText(t("chatMessageFailed"))).toBeTruthy();
  expect(emptyFailed!.getByText(t("chatMessageFailedHint"))).toBeTruthy();
  expect(emptyFailed!.getByRole("link", { name: t("chatViewRunLog") }).getAttribute("href"))
    .toBe(paths.run(workspace.slug, "run-fail-empty"));
  expect(emptyFailed!.queryByRole("button", { name: t("chatCopyMessage") })).toBeNull();

  expect(bodyFailed!.getByText(t("chatMessageFailed"))).toBeTruthy();
  expect(bodyFailed!.queryByText(t("chatMessageFailedHint"))).toBeNull();
  expect(bodyFailed!.getByRole("link", { name: t("chatViewRunLog") }).getAttribute("href"))
    .toBe(paths.run(workspace.slug, "run-fail-body"));
  expect(bodyFailed!.getByRole("button", { name: t("chatCopyMessage") })).toBeTruthy();
});

test("ChatDetailPage links the agent even when the chat title falls back to its name", async () => {
  const untitled = mountChatRoute(
    <ChatDetailPage id="chat-1" />,
    paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder({
      ...emptyDetail,
      chat: wireChat({ title: "" }),
      messages: [wireMessage({ body: "你好" })],
    }),
  );
  const heading = await screen.findByRole("heading", { name: boundAgent.name });
  const header = heading.closest("header")!;
  expect(within(header).getByRole("link", { name: new RegExp(boundAgent.name) })).toBeTruthy();
  untitled.unmount();

  mountChatRoute(
    <ChatDetailPage id="chat-1" />,
    paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder({
      ...emptyDetail,
      chat: wireChat({ title: boundAgent.name }),
      messages: [wireMessage({ body: "你好" })],
    }),
  );
  const sameHeading = await screen.findByRole("heading", { name: boundAgent.name });
  expect(within(sameHeading.closest("header")!).getByRole("link", { name: new RegExp(boundAgent.name) })).toBeTruthy();
});

test("ChatComposer supports @ 6-entity mentions, / skill chips, project context, and Chief of Staff starter cards", async () => {
  const chiefAgent = {
    ...boundAgent,
    id: "12345678-1111-4111-8111-123456789001",
    name: "总控",
    is_chief_of_staff: true,
  };
  const projectId = "12345678-2222-4222-8222-123456789002";
  const squadId = "12345678-3333-4333-8333-123456789003";
  const workflowId = "12345678-4444-4444-8444-123456789004";
  const issueId = "12345678-5555-4555-8555-123456789005";
  const docId = "12345678-6666-4666-8666-123456789006";
  const chiefChat = wireChat({ id: "chat-chief", agent_id: chiefAgent.id, title: "" });
  const sentMessages: unknown[] = [];

  const { writes } = mountChatRoute(
    <ChatDetailPage id="chat-chief" />,
    paths.chat(workspace.slug, "chat-chief"),
    (path, method) => {
      if (path === "/api/chats/chat-chief" && method === "GET") {
        return Response.json({
          chat: chiefChat,
          messages: sentMessages,
          active_run: null,
          queued_runs: [],
          pending_draft_recovery: null,
        });
      }
      if (path === "/api/chats/chat-chief/messages" && method === "POST") {
        const msg = wireMessage({ id: "msg-sent", chat_id: "chat-chief", body: "sent" });
        sentMessages.push(msg);
        return Response.json({ message: msg, run: null, run_input: null }, { status: 201 });
      }
      if (path === "/api/agents") return Response.json({ agents: [boundAgent, chiefAgent] });
      if (path === "/api/agents/workload") return Response.json({ agents: [{ agent_id: chiefAgent.id, online: true, queued: 0, running: 0 }] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
      if (path === "/api/members") return Response.json({ members: memberList });
      if (path === "/api/squads") {
        return Response.json({
          squads: [{
            id: squadId, workspace_id: workspace.id, name: "Core Squad", description: "", instructions: "",
            mode: "leader_dispatch", leader_agent_id: chiefAgent.id, members: [], created_by: "alice",
            archived_at: null, created_at: time, updated_at: time,
          }],
        });
      }
      if (path === "/api/issues") {
        return Response.json({
          issues: [{
            id: issueId, number: 42, identifier: "ACM-42", title: "Fix login", description: "",
            status_key: "todo", priority: "medium", position: 1, project_id: null, parent_id: null,
            assignee: null, creator: { type: "member", id: "alice" }, labels: [], revision: 1,
            start_date: null, due_date: null, sub_issue_count: 0, sub_issue_done_count: 0,
            created_at: time, updated_at: time,
          }],
          next_cursor: null,
        });
      }
      if (path === "/api/projects") {
        return Response.json({
          projects: [{
            id: projectId, name: "Baton Web", icon: "", status: "in_progress", priority: "high",
            lead: null, start_date: null, target_date: null, workflow_id: workflowId,
            creator: { type: "member", id: "alice" }, created_at: time, updated_at: time,
            progress: { done: 0, total: 1, cancelled: 0, percent: 0 },
          }],
        });
      }
      if (path === "/api/workflows") {
        return Response.json({
          workflows: [{
            id: workflowId, name: "Ship Flow", description: "", is_default: false, created_by: "alice",
            created_at: time, updated_at: time, steps: [],
          }],
        });
      }
      if (path === "/api/docs") {
        return Response.json({
          docs: [{
            id: docId, workspace_id: workspace.id, project_id: null, parent_id: null, title: "Launch plan", icon: "doc",
            position: 1, revision: 1, created_by_type: "member", created_by_id: "alice", updated_by_type: "member",
            updated_by_id: "alice", archived_at: null, created_at: time, updated_at: time,
          }],
        });
      }
      if (path === "/api/skills") {
        return Response.json({
          skills: [{
            id: "skill-1", workspace_id: workspace.id, name: "code-review", description: "Strict review checklist",
            source_kind: "manual", source_url: "", source_ref: "", created_by: "alice",
            created_at: time, updated_at: time,
          }],
        });
      }
      return failure("not_found", 404);
    },
  );

  // Chief of Staff empty state displays 3 rich clickable starter cards.
  const starters = await screen.findByRole("group", { name: t("chatChiefStartersLabel", { name: chiefAgent.name }) });
  expect(within(starters).getAllByRole("button")).toHaveLength(3);
  fireEvent.click(within(starters).getByRole("button", { name: new RegExp(t("chatChiefStarterBoardTitle"), "u") }));
  const composer = screen.getByLabelText(t("chatComposerLabel"));
  expect(composer).toHaveProperty("value", t("chatChiefStarterBoardPrompt"));

  // An input method or a paste adds text with no key event, so React first learns the new caret during the
  // Enter that picks the mention. The caret still lands after the inserted name.
  composer.focus();
  fireEvent.focusIn(composer);
  fireEvent.change(composer, { target: { value: "@Bato tail", selectionStart: 5, selectionEnd: 5 } });
  await within(await screen.findByRole("listbox", { name: t("mentionActors") })).findByText("Baton Web");
  fireEvent.change(composer, { target: { value: "@Baton tail", selectionStart: 6, selectionEnd: 6 } });
  fireEvent.keyDown(composer, { key: "Enter" });
  const picked = (composer as HTMLTextAreaElement).value;
  expect(picked).toMatch(/^@Baton.* {2}tail$/u);
  expect(composer).toHaveProperty("selectionStart", picked.length - " tail".length);

  // A document link stores no title. The input still shows the title that was picked.
  fireEvent.change(composer, { target: { value: "@Launch", selectionStart: 7, selectionEnd: 7 } });
  fireEvent.click(await within(await screen.findByRole("listbox", { name: t("mentionActors") })).findByText("Launch plan"));
  expect(composer).toHaveProperty("value", "@Launch plan ");
  expect(composer.parentElement?.querySelector("mark")?.textContent).toBe("@Launch plan");

  // Typing @ opens the grouped 6-kind mention popover; the input shows the name, the message carries the link.
  fireEvent.change(composer, { target: { value: "Review @", selectionStart: 8, selectionEnd: 8 } });
  const mentionList = await screen.findByRole("listbox", { name: t("mentionActors") });
  await within(mentionList).findByText("Baton Web");
  expect(within(mentionList).getAllByText("总控")).toHaveLength(2);
  expect(within(mentionList).getByText("Core Squad")).toBeTruthy();
  expect(within(mentionList).getByText("ACM-42")).toBeTruthy();
  expect(within(mentionList).getByText("Ship Flow")).toBeTruthy();
  expect(composer.parentElement?.querySelector("mark")).toBeNull();
  fireEvent.click(within(mentionList).getByText("Baton Web"));
  expect(composer).toHaveProperty("value", "Review @Baton Web ");
  expect(composer.parentElement?.querySelector("mark")?.textContent).toBe("@Baton Web");

  fireEvent.change(composer, { target: { value: "Review @Baton Web @Baton Web " } });
  expect(composer.parentElement?.querySelectorAll("mark")).toHaveLength(1);

  // Typing / opens skill selector and attaches removable skill chip.
  const withSlash = "Review @Baton Web /code";
  fireEvent.change(composer, { target: { value: withSlash, selectionStart: withSlash.length, selectionEnd: withSlash.length } });
  const skillList = await screen.findByRole("listbox", { name: t("composerSkillListLabel") });
  await within(skillList).findByText("/code-review");
  fireEvent.keyDown(composer, { key: "Enter" });
  expect(screen.getByLabelText(t("composerSkillSelected", { name: "code-review" }))).toBeTruthy();

  // Pick project context in footer toolbar.
  click(t("chatComposerAdd"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("composerProjectContextLabel") }));
  const projectList = await screen.findByRole("listbox", { name: t("composerProjectContextLabel") });
  fireEvent.click(await within(projectList).findByText("Baton Web"));

  // Sending includes skill_slug and context_project_id.
  fireEvent.click(screen.getByRole("button", { name: t("chatSend") }));
  await waitFor(() => expect(writes.some(write => write.path === "/api/chats/chat-chief/messages")).toBe(true));
  const sent = writes.find(write => write.path === "/api/chats/chat-chief/messages");
  expect(sent?.body).toMatchObject({
    body: `Review [@Baton Web](mention://project/${projectId}) `,
    skill_slug: "code-review",
    context_project_id: projectId,
  });
});

test("a chief greets an empty chat and hides the opening after the first message", async () => {
  const chief = { ...boundAgent, name: "总管", is_chief_of_staff: true };
  const show = (messages: ReturnType<typeof wireMessage>[]) => mountChatRoute(
    <ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"),
    chatRouteResponder({ ...emptyDetail, messages }, [chief]),
  );
  const opening = "我是总管，这个工作区的总控。你不用记住该找哪个智能体，把事情告诉我，我来理清楚、派给合适的人，并告诉你去哪看进展。可以从下面选一个开始，也可以直接说。";
  const empty = show([]);
  expect(await screen.findByText(opening)).toBeTruthy();
  const group = screen.getByRole("group", { name: "总管推荐开场" });
  const buttons = within(group).getAllByRole("button");
  expect(buttons).toHaveLength(3);
  ["搭好任务看板", "先交给我一件事", "让日报自己写好"].forEach((title, index) => {
    expect(within(buttons[index]!).getByText(title)).toBeTruthy();
  });
  expect(empty.writes).toEqual([]);
  empty.unmount();

  show([wireMessage({ body: "已有内容" })]);
  expect(await screen.findByText("已有内容")).toBeTruthy();
  expect(screen.queryByText(opening)).toBeNull();
  expect(screen.queryByRole("group", { name: "总管推荐开场" })).toBeNull();
});

test("shows a follow-up under its reply, opens wakeup actions, and discloses fired text", async () => {
  const summary = "等待 BAT-12 完成交付";
  let wakeup = {
    id: "wakeup-1", workspace_id: workspace.id, chat_id: "chat-1", agent_id: boundAgent.id,
    status: "pending", kind: "condition", created_run_id: "run-1",
    condition: { type: "issue_status", issue_identifier: "BAT-12", statuses: ["in_review", "done"] },
    prompt: "Check BAT-12", summary, fire_at: laterTime, created_at: time, updated_at: time,
  };
  const unmatched = {
    ...wakeup, id: "unmatched-wakeup", summary: "", fire_at: "2026-11-27T03:00:00Z", created_run_id: null,
    condition: { ...wakeup.condition, type: "children_done", issue_identifier: "BAT-91" },
  };
  let failed = { ...unmatched, id: "failed-wakeup", status: "failed" };
  const fired = { ...unmatched, id: "fired-wakeup", status: "fired", mode: "repeat", fired_reason: "deadline" };
  let confirmRetry: (() => void) | undefined;
  const earlierFire = "[Follow-up Wakeup]\nAwaited: Sub-issues done.\nFired because: condition_met\nObserved: Done.";
  const detail = chatRouteResponder({
    chat: wireChat({ pending_wakeups: 2 }),
    messages: [
      wireMessage({ role: "assistant", author_type: "agent", author_id: boundAgent.id, body: "I will follow up." }),
      wireMessage({ id: "fired-message", turn_seq: 2, run_id: "another-run", wakeup_id: "fired-wakeup", body: earlierFire }),
    ],
  });
  const { writes } = mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), (path, method) => {
    if (path === "/api/chats/chat-1/wakeups") {
      return Response.json({ wakeups: [unmatched, failed, wakeup, fired] });
    }
    if (path === "/api/wakeups/wakeup-1" && method === "PATCH") {
      wakeup = { ...wakeup, fire_at: "2026-11-27T02:30:00Z" };
      return Response.json({ wakeup });
    }
    if (path === "/api/wakeups/failed-wakeup" && method === "PATCH") {
      return new Promise<Response>(resolve => {
        confirmRetry = () => {
          failed = { ...failed, status: "pending" };
          resolve(Response.json({ wakeup: failed }));
        };
      });
    }
    return detail(path, method);
  });
  const transcript = await screen.findByRole("region", { name: t("chatMessagesLabel") });
  const card = await within(transcript).findByText(summary);
  expect(card.closest("details")?.previousElementSibling?.textContent).toContain("I will follow up.");
  expect(card.closest("details")?.textContent).toContain("「审核中」或「已完成」");
  const bar = await screen.findByRole("button", { name: /等待 BAT-12 完成交付.*等待汇报/ });
  expect(bar.textContent).toContain(t("wakeupPendingSummary", { count: 2 }));
  expect(bar.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(bar);
  expect(bar.getAttribute("aria-expanded")).toBe("true");
  const panel = within(screen.getByRole("region", { name: t("chatWakeupsBannerLabel") }));
  expect(panel.getByText("BAT-91 的子任务全部完成", { selector: '[data-wakeup-id="unmatched-wakeup"] p' })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "重试唤醒" }));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/wakeups/failed-wakeup", method: "PATCH", body: { status: "pending" },
  }));
  expect(bar.textContent).toContain(t("wakeupPendingSummary", { count: 2 }));
  await act(async () => confirmRetry?.());
  await within(bar).findByText(t("wakeupPendingSummary", { count: 3 }));

  const wakeupRow = panel.getAllByRole("listitem")
    .find(item => item.getAttribute("data-wakeup-id") === wakeup.id)!;
  fireEvent.click(within(wakeupRow).getByRole("button", { name: t("wakeupRescheduleCustom") }));
  fireEvent.change(within(wakeupRow).getByRole("combobox", { name: "改期方式" }), { target: { value: "1h" } });
  fireEvent.click(within(wakeupRow).getByRole("button", { name: t("wakeupRescheduleSave") }));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/wakeups/wakeup-1", method: "PATCH", body: { delay_minutes: 60 },
  }));

  fireEvent.click(within(wakeupRow).getByRole("button", { name: t("issueWakeupEditInstruction") }));
  fireEvent.change(within(wakeupRow).getByLabelText(t("issueWakeupInstruction")), { target: { value: "Recheck the review" } });
  fireEvent.click(within(wakeupRow).getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/wakeups/wakeup-1", method: "PATCH", body: { prompt: "Recheck the review" },
  }));
  fireEvent.click(await within(wakeupRow).findByRole("button", { name: t("issueWakeupNow") }));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/wakeups/wakeup-1", method: "PATCH", body: { wake_now: true },
  }));

  const divider = screen.getByText("回来汇报 · 条件已满足");
  expect(divider.closest("details")?.open).toBe(false);
  fireEvent.click(divider);
  expect(divider.closest("details")?.open).toBe(true);
  expect(screen.getByText(earlierFire.split(/\n/u).join(" "))).toBeTruthy();
});

test("the chat list shows waiting for idle chats and omits it during a reply", async () => {
  const idle = wireChat({ pending_wakeups: 1 });
  const busy = wireChat({ id: "chat-busy", title: "正在检查", pending_wakeups: 2, running: true, pinned_at: laterTime });
  const detail = chatRouteResponder({ chat: idle, messages: [] });
  const { client } = mountChatRoute(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, paths.chats(workspace.slug), (path, method) => {
    if (path === "/api/chats") return Response.json({ chats: [busy, idle] });
    if (path === "/api/chats/chat-busy") {
      return Response.json({ chat: busy, messages: [], active_run: wireRun({ chat_id: busy.id, status: "running" }) });
    }
    return detail(path, method);
  });
  expect(await screen.findByText(t("chatWakeupWaitingPreview"))).toBeTruthy();
  const busyRow = screen.getByRole("link", { name: busy.title }).closest("li");
  expect(client.getQueryState(workKeys.chat(workspace.id, busy.id, { limit: 1 }))).toBeUndefined();
  expect(busyRow?.textContent).toContain("正在输入…");
  expect(busyRow?.textContent).not.toContain(t("chatWakeupWaitingPreview"));
  expect(within(busyRow!).getByLabelText("已置顶")).toBeTruthy();
  fireEvent.click(within(busyRow!).getByRole("button", { name: /更多操作/u }));
  expect(screen.getByRole("menuitem", { name: "取消置顶" })).toBeTruthy();
  expect(screen.getByRole("menuitem", { name: t("chatRename") })).toBeTruthy();
  expect(screen.getByRole("menuitem", { name: t("chatArchive") })).toBeTruthy();
  expect(screen.getByRole("menuitem", { name: t("chatAgentSettings") })).toBeTruthy();
});

test("chat composer accepts pasted, dropped, and picked files and waits for uploads before sending", async () => {
  const respond = chatRouteResponder(emptyDetail);
  const { api, writes } = mountChatRoute(<ChatDetailPage id="chat-1" />, "/ws/acme/chats/chat-1",
    (path, method) => {
      if (path.endsWith("/messages") && method === "POST") {
        return Response.json({ message: wireMessage(), run: null, run_input: null }, { status: 201 });
      }
      if (path === "/api/attachments/drop.txt" && method === "DELETE") return new Response(null, { status: 204 });
      return respond(path, method);
    });
  const uploaded = (file: File) => ({
    id: file.name, filename: file.name, size: file.size, contentType: file.type,
    url: "/api/attachments/" + file.name, createdAt: time,
  });
  const uploads = vi.spyOn(api, "uploadAttachment");
  uploads.mockImplementationOnce((file, options) => {
    options?.onProgress?.({ loaded: 1, total: 4 });
    return new Promise(resolve => { finish = () => resolve(uploaded(file)); });
  }).mockImplementation(async file => uploaded(file));
  let finish: (() => void) | undefined;
  const input = await screen.findByRole("textbox", { name: t("chatComposerLabel") });
  fireEvent.paste(input, { clipboardData: { files: [new File(["abcd"], "paste.png", { type: "image/png" })] } });
  expect((await screen.findByRole("progressbar", { name: "paste.png" })).getAttribute("value")).toBe("1");
  expect(screen.getByRole("button", { name: t("chatSend") })).toHaveProperty("disabled", true);
  fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
  expect(writes).toHaveLength(0);
  await act(async () => finish?.());

  fireEvent.drop(input, { dataTransfer: { files: [new File(["a"], "drop.txt", { type: "text/plain" })] } });
  const pickerClick = vi.spyOn(HTMLInputElement.prototype, "click");
  click(t("chatComposerAdd"));
  fireEvent.click(screen.getByRole("menuitem", { name: "上传图片或文件" }));
  expect(pickerClick.mock.instances[0]).toBe(screen.getByLabelText(t("issueAttachFiles")));
  pickerClick.mockRestore();
  fireEvent.change(screen.getByLabelText(t("issueAttachFiles")), {
    target: { files: [new File(["b"], "pick.txt", { type: "text/plain" })] },
  });
  await waitFor(() => expect(uploads).toHaveBeenCalledTimes(3));
  click(t("issueRemoveNamedAttachment", { name: "drop.txt" }));
  await waitFor(() => expect(screen.queryByText("drop.txt")).toBeNull());
  click(t("chatSend"));
  await waitFor(() => expect(writes.find(entry => entry.path.endsWith("/messages"))?.body).toMatchObject({
    body: "", attachment_ids: ["paste.png", "pick.txt"],
  }));
});

test("chat composer keeps the workspace-wide mention readable and sends its canonical link", async () => {
  const respond = chatRouteResponder(emptyDetail);
  const { writes } = mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), (path, method) =>
    path.endsWith("/messages") && method === "POST"
      ? Response.json({ message: wireMessage(), run: null, run_input: null }, { status: 201 })
      : respond(path, method),
  );
  const input = await screen.findByRole("textbox", { name: t("chatComposerLabel") });
  fireEvent.change(input, { target: { value: "@all" } });
  fireEvent.click(await screen.findByRole("option", { name: /全体成员/u }));
  expect(input).toHaveProperty("value", "@全体成员 ");
  click(t("chatSend"));
  await waitFor(() => expect(writes[0]?.body).toMatchObject({ body: "[@全体成员](mention://all/all) " }));
});

test("queued wakeups display their instruction and disable editing", async () => {
  const wakeup = {
    id: "wakeup-queued", workspace_id: workspace.id, chat_id: "chat-1", agent_id: boundAgent.id,
    status: "fired", kind: "time", fired_run_id: "run-queued-wakeup", fired_reason: "time",
    prompt: "汇总验证结果", fire_at: laterTime, created_at: time, updated_at: time,
  };
  const respond = chatRouteResponder({
    ...emptyDetail,
    active_run: wireRun({ id: "run-active" }),
    queued_runs: [wireRun({ id: wakeup.fired_run_id, status: "queued", trigger_kind: "wakeup" })],
    messages: [wireMessage({ run_id: wakeup.fired_run_id, wakeup_id: wakeup.id, body: "[Follow-up Wakeup]\nRaw dispatch payload" })],
  });
  mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), (path, method) =>
    path.endsWith("/wakeups") ? Response.json({ wakeups: [wakeup] }) : respond(path, method),
  );
  const queue = await screen.findByRole("region", { name: t("chatQueuedCount", { count: 1 }) });
  expect(await within(queue).findByText("唤醒汇报")).toBeTruthy();
  expect(await within(queue).findByText(/汇总验证结果/u)).toBeTruthy();
  expect(within(queue).queryByText(/Follow-up Wakeup/u)).toBeNull();
  expect(within(queue).getByRole("button", { name: t("chatQueuedEditLabel") })).toHaveProperty("disabled", true);
  expect(within(queue).getByRole("button", { name: t("chatQueuedDeleteLabel") })).toHaveProperty("disabled", false);
  expect(within(queue).getByRole("button", { name: t("chatQueuedSendNow") })).toHaveProperty("disabled", false);
});

test("autopilot messages render with automated attribution and queued autopilot runs disable editing", async () => {
  const respond = chatRouteResponder({
    ...emptyDetail,
    active_run: wireRun({ id: "run-active" }),
    queued_runs: [wireRun({ id: "run-queued-ap", status: "queued", trigger_kind: "autopilot" })],
    messages: [
      wireMessage({ id: "m-ap-1", turn_seq: 1, author_type: "autopilot", author_id: "ap-1", body: "Check nightly metrics" }),
      wireMessage({ id: "m-ap-q", turn_seq: 2, run_id: "run-queued-ap", author_type: "autopilot", author_id: "ap-1", body: "Queued nightly metrics" }),
    ],
  });
  mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), respond);
  expect((await screen.findAllByText(t("chatMessageAutopilot"))).length).toBeGreaterThanOrEqual(1);
  expect(screen.getByText("Check nightly metrics")).toBeTruthy();
  const queue = await screen.findByRole("region", { name: t("chatQueuedCount", { count: 1 }) });
  expect(within(queue).getByText(t("chatQueuedAutopilot"))).toBeTruthy();
  expect(within(queue).getByRole("button", { name: t("chatQueuedEditLabel") })).toHaveProperty("disabled", true);
  expect(within(queue).getByRole("button", { name: t("chatQueuedDeleteLabel") })).toHaveProperty("disabled", false);
});

test("viewing a chat records only the last committed reply in the visible transcript", async () => {
  let newest = "seen-reply";
  const { writes, client } = mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), (path, method) => {
    if (path.endsWith("/read")) return new Response(null, { status: 204 });
    return chatRouteResponder({
      ...emptyDetail,
      unread_message_id: newest,
      messages: [wireMessage({ id: newest, role: "assistant", author_type: "agent", body: "Latest reply" })],
    })(path, method);
  });
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/chats/chat-1/read", method: "POST", body: { message_id: "seen-reply" },
  }));
  newest = "next-reply";
  await act(async () => {
    await client.invalidateQueries({ queryKey: workKeys.chat(workspace.id, "chat-1") });
  });
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/chats/chat-1/read", method: "POST", body: { message_id: "next-reply" },
  }));
});

test("issue references in chat render live chips and preserve the focus preview", async () => {
  const id = "12345678-aaaa-4aaa-aaaa-123456789abc";
  const current = { ...issue(42, "in_progress"), id, title: "Investigate build failures" };
  const href = paths.issue(workspace.slug, current.identifier);
  const respond = chatRouteResponder({
    ...emptyDetail,
    messages: [wireMessage({ body: `[Old title](mention://issue/${id}) [Issue link](${href}) [Missing issue](${paths.issue(workspace.slug, "ACM-55")}) [External](https://elsewhere.test${href})` })],
  });
  mountChatRoute(<ChatDetailPage id="chat-1" />, paths.chat(workspace.slug, "chat-1"), (path, method) => {
    if (path === `/api/issues/${id}` || path === `/api/issues/${current.identifier}`) return Response.json(current);
    if (path === "/api/issues/ACM-55") return failure("not_found", 404);
    if (path === "/api/statuses") return Response.json({
      statuses: [{ key: "in_progress", name: "Working", category: "started", color: "#ffa500", position: 1, is_builtin: true }],
    });
    return respond(path, method);
  });
  const name = new RegExp(`${current.identifier}.*${current.title}`);
  await waitFor(() => expect(screen.getAllByRole("link", { name })).toHaveLength(2));
  const links = screen.getAllByRole("link", { name });
  for (const link of links) {
    expect(link.getAttribute("href")).toBe(href);
    expect(link.querySelector("svg")).toBeTruthy();
  }
  expect(screen.getByRole("link", { name: "Missing issue" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "External" }).getAttribute("target")).toBe("_blank");
  fireEvent.focus(links[0]!);
  expect(await screen.findByRole("tooltip", { name: new RegExp(current.identifier) })).toBeTruthy();
});

test("chat transcript shows an attachment-only message with an image and a download link", async () => {
  const attachment = { created_at: time, size: 12 };
  mountChatRoute(<ChatDetailPage id="chat-1" />, "/ws/acme/chats/chat-1", chatRouteResponder({
    ...emptyDetail,
    messages: [wireMessage({ body: "", attachments: [
      { ...attachment, id: "picture", filename: "capture.png", content_type: "image/png", url: "/api/attachments/picture" },
      { ...attachment, id: "log", filename: "build.txt", content_type: "text/plain", url: "/api/attachments/log" },
    ] })],
  }));
  expect((await screen.findByRole("img", { name: "capture.png" })).getAttribute("src")).toBe("https://baton.test/api/attachments/picture");
  expect(screen.getByRole("link", { name: /build.txt/ }).getAttribute("href")).toBe("https://baton.test/api/attachments/log?download=1");
  click(t("chatIssueCreate"));
  expect(within(await screen.findByRole("dialog")).getByText(/capture\.png.*build\.txt/u)).toBeTruthy();
});

test("an ended steer keeps the draft and explains the new turn before retry", async () => {
  let active: ReturnType<typeof wireRun> | null = wireRun({ id: "running", status: "running", steerable: true });
  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path === "/api/chats/chat-1/messages" && method === "POST") {
      if (active) {
        active = null;
        return failure("busy_run_state_changed", 409, { details: { busy_recipients: [] } });
      }
      return Response.json({ message: wireMessage(), run: null, run_input: null }, { status: 201 });
    }
    return chatRouteResponder({ ...emptyDetail, active_run: active })(path, method);
  });
  const composer = await screen.findByLabelText(t("chatComposerLabel"));
  await screen.findByRole("radiogroup", { name: t("chatBusyModeLabel") });
  fireEvent.change(composer, { target: { value: "Please check again" } });
  click(t("chatSend"));
  expect(await screen.findByText(/已结束.*草稿.*新一轮/u)).toBeTruthy();
  expect(composer).toHaveProperty("value", "Please check again");
  click(t("chatSend"));
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[0]?.body).toMatchObject({ busy_action: "steer", target_run_id: "running" });
  expect(writes[1]?.body).not.toHaveProperty("busy_action");
});

test.each(["periodic", "review_decided"])("schedules a chat %s rule from the waiting bar", async kind => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date(time) });
  const periodicEnd = "2026-12-04T00:45:00.000Z";
  const rule = { id: "rule", chat_id: "chat-1", workspace_id: workspace.id, agent_id: boundAgent.id,
    prompt: "Check in", fire_at: laterTime, status: "pending", created_at: time, updated_at: time };
  const { writes } = mountSettings(<ChatDetailPage id="chat-1" />, (path, method) => {
    if (path.endsWith("/wakeups")) return Response.json(method === "POST" ? rule : { wakeups: [rule] });
    return chatRouteResponder(emptyDetail)(path, method);
  });
  fireEvent.click(await screen.findByRole("button", { name: t("wakeupScheduleButton") }));
  const form = within(screen.getByRole("region", { name: t("chatWakeupsBannerLabel") }));
  fireEvent.change(form.getByLabelText(t("issueWakeupWhen")), { target: { value: kind } });
  if (kind === "periodic") {
    const end = form.getByLabelText<HTMLInputElement>(t("issueWakeupPeriodicEnd"));
    expect(new Date(end.value).toISOString()).toBe(periodicEnd);
    expect(end.required).toBe(true);
    const interval = form.getByLabelText<HTMLInputElement>(t("wakeupIntervalMinutes"));
    fireEvent.change(interval, { target: { value: "10065" } });
    expect(interval.validity.rangeOverflow).toBe(true);
    fireEvent.change(interval, { target: { value: "10064" } });
    expect(interval.checkValidity()).toBe(true);
  } else {
    fireEvent.change(form.getByLabelText(t("issueWakeupOtherIssueLabel")), { target: { value: "BAT-12" } });
  }
  fireEvent.change(form.getByLabelText(t("wakeupPromptLabel")), { target: { value: "Check in" } });
  fireEvent.click(form.getByRole("button", { name: t("wakeupSubmit") }));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/chats/chat-1/wakeups", method: "POST", body: expect.objectContaining({
      prompt: "Check in",
      ...(kind === "periodic"
        ? { condition: { type: kind, interval_minutes: 10064 }, fire_at: periodicEnd }
        : { condition: { type: kind, issue: "BAT-12" } }),
    }),
  }));
});

test("an open chat can send on an unshared bound runtime even without its owner's directory entry", async () => {
  const { fetch } = mountSettings(<ChatDetailPage id="chat-1" />, path => {
    if (path === "/api/chats/chat-1") return Response.json({ chat: wireChat(), messages: [], queued_runs: [], active_run: null });
    if (path === "/api/agents") return Response.json({ agents: [{ ...boundAgent, runtime_status: "offline" }] });
    if (path === "/api/agents/workload") return Response.json({ agents: [{ agent_id: boundAgent.id, online: true, queued: 0, running: 0 }] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("unexpected", 500);
  }, "member");
  const composer = await screen.findByLabelText(t("chatComposerLabel"));
  fireEvent.change(composer, { target: { value: "Review the change" } });
  await waitFor(() => expect(screen.getByRole("button", { name: t("chatSend") })).toHaveProperty("disabled", false));
  expect(fetch.mock.calls.some(([url]) => String(url).endsWith("/api/agents/workload"))).toBe(true);
  expect(screen.queryByText(runtimeMac.machine_name)).toBeNull();
});

test("hidden runtime heartbeat prefers workload, falls back to the binding, and respects directory errors", () => {
  const agent = AgentSchema.parse({ ...boundAgent, runtime_status: "online" });
  const heartbeat = AgentWorkloadSchema.parse({ agent_id: agent.id, online: false, queued: 0, running: 0 });
  const workload = new Map([[agent.id, heartbeat]]);
  expect(describeChatExecutor(agent, [], [], { workload, membersError: true }, "workspace")).toMatchObject({
    canProceed: true, hasRuntime: true, runtimeOnline: false, machineName: null, ownerName: null,
    badgeText: t("agentRuntimeNotShared"), disclosureText: t("chatWorkspaceNoticeUnshared"),
  });
  expect(describeChatExecutor(agent, [], []).runtimeOnline).toBe(true);
  expect(describeChatExecutor(AgentSchema.parse(boundAgent), [], []).runtimeOnline).toBeNull();
  expect(describeChatExecutor(agent, undefined, [], { runtimesError: true })).toMatchObject({
    status: "error", canProceed: false,
    badgeText: t("chatExecutorUnavailable"), disclosureText: t("chatPrivacyNoticeUnavailableRuntime"),
  });
  for (const state of [{ agentsPending: true }, { agentsError: true }, { runtimesPending: true }, { runtimesError: true }]) {
    expect(describeChatExecutor(agent, [], [], state).canProceed).toBe(false);
  }
  const runtime = RuntimeSchema.parse(runtimeMac);
  for (const state of [{ membersPending: true }, { membersError: true }]) {
    expect(describeChatExecutor(agent, [runtime], [], { currentUser: { id: runtime.ownerUserId, name: "Owner" }, ...state }).canProceed).toBe(false);
  }
});
