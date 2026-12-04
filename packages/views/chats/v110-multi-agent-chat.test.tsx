import { createApiClient } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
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

test("keeps historical replies borderless and sends to the fixed chat agent through the compact composer", async () => {
  const currentAgentId = agentCodex.id;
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
    if (path === "/api/chats/chat-multi/messages" && method === "POST") {
      return Response.json({
        message: wireMessage({ id: "m-u3", turn_seq: 5, body: (body as { body: string }).body, run_id: "run-3" }),
        run: wireRun({ id: "run-3", agent_id: agentCodex.id }),
        run_input: null,
      }, { status: 201 });
    }
    if (path.endsWith("/wakeups")) return Response.json({ wakeups: [] });
    if (path.endsWith("/suggestions")) return Response.json({ message_id: null, suggestions: [] });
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

  const reply = (await screen.findByText("Here is the PostgreSQL migration.")).closest("article")!;
  expect(reply.className).not.toContain("border");
  expect(within(reply).queryByText("Claude Architect")).toBeNull();
  expect(screen.queryByTestId("chat-agent-handoff-divider")).toBeNull();
  expect(screen.queryByTestId("chat-agent-switcher")).toBeNull();
  const more = screen.getByRole("button", { name: t("chatMoreActions") });
  expect(more.closest("header")?.classList.contains("h-12")).toBe(true);
  fireEvent.click(more);
  expect(screen.getByRole("menuitem", { name: t("chatAgentSettings") })).toBeTruthy();
  expect(screen.queryByRole("region", { name: t("chatWakeupsBannerLabel") })).toBeNull();
  fireEvent.click(screen.getByRole("menuitem", { name: t("wakeupScheduleButton") }));
  expect(await screen.findByLabelText(t("wakeupPromptLabel"))).toBeTruthy();
  fireEvent.click(within(screen.getByRole("region", { name: t("chatWakeupsBannerLabel") })).getByRole("button", { name: t("cancel") }));
  expect(screen.queryByRole("region", { name: t("chatWakeupsBannerLabel") })).toBeNull();
  click(t("chatComposerAdd"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("chatMentionMenu") }));
  const composer = screen.getByLabelText(t("chatComposerLabel"));
  expect(composer).toHaveProperty("value", "@");
  fireEvent.change(composer, { target: { value: "Summarize final changes" } });
  click(t("chatSend"));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]?.body).toEqual({ body: "Summarize final changes", client_op_id: expect.any(String) });
});
