import { applyRealtimeEvents, createApiClient } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { failure } from "../settings/settings-test-support";
import { activeAgent, click, me, setup, workspace } from "../test-support";
import { ChatDetailPage } from "./chat-detail-page";

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const time = "2026-12-02T01:00:00Z";
const laterTime = "2026-12-02T01:05:00Z";

const runtimeClaude = {
  id: "rt-claude",
  workspace_id: workspace.id,
  owner_user_id: "alice",
  machine_id: "machine-studio",
  machine_name: "Mac Studio",
  cli_kind: "claude",
  cli_version: "2.1.0",
  max_concurrency: 2,
  boot_id: "boot-claude",
  generation: 1,
  last_heartbeat_at: time,
  created_at: time,
  updated_at: time,
  online: true,
};

const runtimeCodex = {
  id: "rt-codex",
  workspace_id: workspace.id,
  owner_user_id: "alice",
  machine_id: "machine-studio",
  machine_name: "Mac Studio",
  cli_kind: "codex",
  cli_version: "0.45.0",
  max_concurrency: 2,
  boot_id: "boot-codex",
  generation: 1,
  last_heartbeat_at: time,
  created_at: time,
  updated_at: time,
  online: true,
};

const agentClaude = {
  ...activeAgent,
  id: "agent-claude",
  name: "Claude Architect",
  avatar: "fox",
  runtime_id: runtimeClaude.id,
};

const agentCodex = {
  ...activeAgent,
  id: "agent-codex",
  name: "Codex Reviewer",
  avatar: "owl",
  runtime_id: runtimeCodex.id,
};

const members = [
  { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
];

function wireChat(overrides: Record<string, unknown> = {}) {
  return {
    id: "chat-multi",
    workspace_id: workspace.id,
    owner_user_id: "alice",
    agent_id: agentClaude.id,
    title: "Cross-Harness Architecture",
    visibility: "private",
    auto_mode: false,
    next_turn_seq: 3,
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
    chat_id: "chat-multi",
    turn_seq: 1,
    role: "user",
    author_type: "member",
    author_id: "alice",
    body: "Design the peer mailbox schema",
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
    chat_id: "chat-multi",
    squad_id: null,
    agent_id: agentClaude.id,
    runtime_id: runtimeClaude.id,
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

test("renders per-turn assistant authors & CLI badges, handoff divider, and switches responding agent from ChatComposer", async () => {
  let currentAgentId = agentCodex.id;
  const writes: Array<{ path: string; method: string; body: unknown }> = [];

  const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
    const parsedUrl = new URL(String(url));
    const path = parsedUrl.pathname;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method !== "GET") writes.push({ path, method, body });

    if (path === "/api/chats/chat-multi" && method === "GET") {
      return Response.json({
        chat: wireChat({ agent_id: currentAgentId }),
        messages: [
          wireMessage({ id: "m-u1", turn_seq: 1, role: "user", author_type: "member", author_id: "alice", body: "Draft the schema", run_id: "run-1" }),
          wireMessage({ id: "m-a1", turn_seq: 2, role: "assistant", author_type: "agent", author_id: agentClaude.id, body: "Here is the PostgreSQL migration.", run_id: "run-1" }),
          wireMessage({ id: "m-u2", turn_seq: 3, role: "user", author_type: "member", author_id: "alice", body: "Audit lock ordering", run_id: "run-2" }),
          wireMessage({ id: "m-a2", turn_seq: 4, role: "assistant", author_type: "agent", author_id: agentCodex.id, body: "Lock rank 15 is strictly monotonic.", run_id: "run-2" }),
        ],
        active_run: null,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/chats/chat-multi" && method === "PATCH") {
      currentAgentId = (body as { agent_id: string }).agent_id;
      return Response.json({ chat: wireChat({ agent_id: currentAgentId }) });
    }
    if (path === "/api/chats/chat-multi/messages" && method === "POST") {
      return Response.json({
        message: wireMessage({ id: "m-u3", turn_seq: 5, body: (body as { body: string }).body, run_id: "run-3" }),
        run: wireRun({ id: "run-3", agent_id: (body as { agent_id: string }).agent_id }),
        run_input: null,
      }, { status: 201 });
    }
    if (path.endsWith("/wakeups")) return Response.json({ wakeups: [] });
    if (path.endsWith("/suggestions")) return Response.json({ suggestions: [] });
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path === "/api/agents") return Response.json({ agents: [agentClaude, agentCodex] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeClaude, runtimeCodex] });
    if (path === "/api/members") return Response.json({ members });
    return failure("unexpected", 500);
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <ChatDetailPage id="chat-multi" />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  // Both historical assistant messages show their respective turn author names and CLI badges!
  const turn1Reply = (await screen.findByText("Here is the PostgreSQL migration.")).closest("article")!;
  const turn2Reply = (await screen.findByText("Lock rank 15 is strictly monotonic.")).closest("article")!;
  expect(within(turn1Reply).getByText("Claude Architect")).toBeTruthy();
  expect(within(turn1Reply).getByText("claude")).toBeTruthy();
  expect(within(turn2Reply).getByText("Codex Reviewer")).toBeTruthy();
  expect(within(turn2Reply).getByText("codex")).toBeTruthy();

  // Engine handoff divider renders once between Turn 1 and Turn 2!
  const dividers = screen.getAllByTestId("chat-agent-handoff-divider");
  expect(dividers).toHaveLength(1);
  expect(within(dividers[0]!).getByText(t("chatAgentHandoffDivider", { agent: "Codex Reviewer" }))).toBeTruthy();

  // Switcher lists both active agents with CLI labels and switches back to Claude Architect.
  const switcher = screen.getByTestId("chat-agent-switcher") as HTMLSelectElement;
  expect(switcher.value).toBe(agentCodex.id);
  expect(within(switcher).getByRole("option", { name: "Claude Architect · Claude Code" })).toBeTruthy();
  expect(within(switcher).getByRole("option", { name: "Codex Reviewer · Codex" })).toBeTruthy();

  fireEvent.change(switcher, { target: { value: agentClaude.id } });
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: "/api/chats/chat-multi",
      method: "PATCH",
      body: { agent_id: agentClaude.id },
    });
  });

  const composer = screen.getByLabelText(t("chatComposerLabel"));
  fireEvent.change(composer, { target: { value: "Summarize final changes" } });
  click(t("chatSend"));

  await waitFor(() => {
    expect(writes.some(w => w.path === "/api/chats/chat-multi/messages")).toBe(true);
  });
  const sent = writes.find(w => w.path === "/api/chats/chat-multi/messages");
  expect(sent?.body).toMatchObject({
    body: "Summarize final changes",
    agent_id: agentClaude.id,
  });
});

test("switching agents while a steerable run is active keeps stream identity on the active agent and queues instead of steering", async () => {
  let currentAgentId = agentClaude.id;
  const writes: Array<{ path: string; method: string; body: unknown }> = [];

  const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
    const parsedUrl = new URL(String(url));
    const path = parsedUrl.pathname;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method !== "GET") writes.push({ path, method, body });

    if (path === "/api/chats/chat-multi" && method === "GET") {
      return Response.json({
        chat: wireChat({ agent_id: currentAgentId }),
        messages: [
          wireMessage({ id: "m-u1", turn_seq: 1, role: "user", body: "Implement migration", run_id: "run-active-claude" }),
        ],
        active_run: wireRun({ id: "run-active-claude", agent_id: agentClaude.id, status: "running", steerable: true }),
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (path === "/api/chats/chat-multi" && method === "PATCH") {
      currentAgentId = (body as { agent_id: string }).agent_id;
      return Response.json({ chat: wireChat({ agent_id: currentAgentId }) });
    }
    if (path === "/api/chats/chat-multi/messages" && method === "POST") {
      return Response.json({
        message: wireMessage({ id: "m-u2", turn_seq: 2, body: (body as { body: string }).body, run_id: "run-queued-codex" }),
        run: wireRun({ id: "run-queued-codex", agent_id: agentCodex.id, status: "queued", steerable: false }),
        run_input: null,
      }, { status: 201 });
    }
    if (path.endsWith("/events")) {
      return Response.json({
        events: [{ seq: 1, kind: "message", payload: { type: "delta", delta: "Writing SQL migration..." }, created_at: time }],
        has_more: false,
        next_after_seq: 1,
      });
    }
    if (path.endsWith("/wakeups")) return Response.json({ wakeups: [] });
    if (path.endsWith("/suggestions")) return Response.json({ suggestions: [] });
    if (path === "/api/agents") return Response.json({ agents: [agentClaude, agentCodex] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeClaude, runtimeCodex] });
    if (path === "/api/members") return Response.json({ members });
    return failure("unexpected", 500);
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const { client } = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <ChatDetailPage id="chat-multi" />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  // Initially Claude is running and steerable, so steer/queue radio group is offered.
  expect(await screen.findByText("Writing SQL migration...")).toBeTruthy();
  expect(screen.getByRole("radio", { name: t("chatBusySteer") })).toBeTruthy();

  // Switch composer agent to Codex Reviewer while Claude's run is still streaming!
  const switcher = screen.getByTestId("chat-agent-switcher") as HTMLSelectElement;
  fireEvent.change(switcher, { target: { value: agentCodex.id } });

  // Steer radios disappear because activeRun belongs to Claude Architect, not Codex Reviewer!
  await waitFor(() => {
    expect(screen.queryByRole("radio", { name: t("chatBusySteer") })).toBeNull();
  });
  expect(
    screen.getByText(t("chatBusyOtherAgentQueueHint", { activeAgent: "Claude Architect", nextAgent: "Codex Reviewer" })),
  ).toBeTruthy();

  // Meanwhile, the live streaming card STILL displays Claude Architect's identity!
  const streamCard = screen.getByText("Writing SQL migration...").closest("article")!;
  expect(within(streamCard).getByText("Claude Architect")).toBeTruthy();

  // Sending a prompt queues it for Codex Reviewer without target_run_id!
  const composer = screen.getByLabelText(t("chatComposerLabel"));
  fireEvent.change(composer, { target: { value: "Review Claude's migration as soon as it finishes" } });
  click(t("chatSend"));

  await waitFor(() => {
    expect(writes.some(w => w.path === "/api/chats/chat-multi/messages")).toBe(true);
  });
  const sent = writes.find(w => w.path === "/api/chats/chat-multi/messages");
  expect(sent?.body).toMatchObject({
    body: "Review Claude's migration as soon as it finishes",
    busy_action: "queue",
    agent_id: agentCodex.id,
  });
  expect((sent?.body as { target_run_id?: unknown }).target_run_id).toBeUndefined();

  //Realtime chat:changed keeps state consistent.
  act(() => {
    applyRealtimeEvents(client, workspace.id, [{
      type: "chat:changed",
      workspace_id: workspace.id,
      actor: null,
      payload: { id: "chat-multi" },
    }]);
  });
});
