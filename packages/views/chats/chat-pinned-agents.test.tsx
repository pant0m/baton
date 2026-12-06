import { createApiClient, paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { AgentDetailPage } from "../agents/agent-detail-page";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { failure } from "../settings/settings-test-support";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, archivedAgent, me, setup, workspace } from "../test-support";
import { ChatsPage, ChatsWorkbench } from "./chats-page";
import { NewChatDialog } from "./new-chat-dialog";
import { QuickChatDrawer } from "./quick-chat-drawer";

afterEach(() => {
  vi.unstubAllGlobals();
});

const time = "2026-12-01T01:00:00Z";
const runtimeMac = {
  id: "rt-mac",
  workspace_id: workspace.id,
  owner_user_id: "alice",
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
const alphaAgent = { ...activeAgent, id: "agent-alpha", name: "Alpha Bot", runtime_id: runtimeMac.id };
const betaAgent = { ...activeAgent, id: "agent-beta", name: "Beta Bot", runtime_id: runtimeMac.id };
const archivedBot = { ...archivedAgent, id: "agent-old", name: "Old Bot", runtime_id: runtimeMac.id };
const members = [{ user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" }];

function mount(
  children: ReactNode,
  pathname: string,
  respond: (path: string, method: string, body: unknown) => Response | Promise<Response>,
) {
  const writes: { path: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, options) => {
    const parsedUrl = new URL(String(url));
    const method = options?.method ?? "GET";
    const body: unknown = typeof options?.body === "string" ? JSON.parse(options.body) : undefined;
    if (method !== "GET") writes.push({ path: parsedUrl.pathname, method, body });
    return respond(parsedUrl.pathname, method, body);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    writes,
    ...setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>{children}</WorkspaceGuard></AuthGuard>, {
      api, cachedMe: me, navigation: { pathname },
    }),
  };
}

test("chats page shows pinned agent avatars with tooltips, starts a new chat on click, and reorders by keyboard", async () => {
  let pins = [
    { agent_id: alphaAgent.id, position: 0, created_at: time },
    { agent_id: betaAgent.id, position: 1, created_at: time },
  ];
  const { writes, navigation } = mount(
    <ChatsWorkbench><ChatsPage /></ChatsWorkbench>,
    paths.chats(workspace.slug),
    (path, method, body) => {
      if (path === "/api/chats" && method === "GET") return Response.json({ chats: [], next_cursor: null });
      if (path === "/api/agents") return Response.json({ agents: [alphaAgent, betaAgent] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
      if (path === "/api/members") return Response.json({ members });
      if (path === "/api/chat/pinned-agents" && method === "GET") return Response.json({ pinned_agents: pins });
      if (path === "/api/chat/pinned-agents/order" && method === "PUT") {
        const ids = (body as { agent_ids: string[] }).agent_ids;
        pins = ids.map((id, position) => ({ agent_id: id, position, created_at: time }));
        return Response.json({ pinned_agents: pins });
      }
      if (path === "/api/chats" && method === "POST") {
        return Response.json({
          chat: {
            id: "chat-new",
            workspace_id: workspace.id,
            owner_user_id: "alice",
            agent_id: (body as { agent_id: string }).agent_id,
            title: "",
            next_turn_seq: 1,
            pending_draft_recovery: null,
            archived_at: null,
            created_at: time,
            updated_at: time,
          },
        }, { status: 201 });
      }
      return failure("unexpected", 500);
    },
  );

  const bar = await screen.findByRole("region", { name: t("chatPinnedAgentsLabel") });
  const alphaButton = within(bar).getByRole("button", { name: t("chatPinnedAgentStart", { name: alphaAgent.name }) });
  expect(within(bar).getByRole("button", { name: t("chatPinnedAgentStart", { name: betaAgent.name }) })).toBeTruthy();
  expect(within(bar).getByRole("tooltip", { name: alphaAgent.name })).toBeTruthy();
  expect(within(bar).getByRole("tooltip", { name: betaAgent.name })).toBeTruthy();

  // Keyboard reorder: Shift+ArrowRight moves Alpha past Beta and keeps focus on Alpha.
  alphaButton.focus();
  fireEvent.keyDown(alphaButton, { key: "ArrowRight", shiftKey: true });
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: "/api/chat/pinned-agents/order",
      method: "PUT",
      body: { agent_ids: [betaAgent.id, alphaAgent.id] },
    });
  });
  await waitFor(() => {
    const ordered = within(bar).getAllByRole("button").map(btn => btn.getAttribute("aria-label"));
    expect(ordered).toEqual([
      t("chatPinnedAgentStart", { name: betaAgent.name }),
      t("chatPinnedAgentStart", { name: alphaAgent.name }),
    ]);
  });
  expect(document.activeElement).toBe(
    within(bar).getByRole("button", { name: t("chatPinnedAgentStart", { name: alphaAgent.name }) }),
  );

  // Clicking a pinned avatar starts a new chat with that agent and navigates to it.
  fireEvent.click(within(bar).getByRole("button", { name: t("chatPinnedAgentStart", { name: betaAgent.name }) }));
  await waitFor(() => {
    expect(writes).toContainEqual({ path: "/api/chats", method: "POST", body: { agent_id: betaAgent.id } });
  });
  expect(navigation.push).toHaveBeenCalledWith(paths.chat(workspace.slug, "chat-new"));
});

test("quick agent picker and new-chat dialog toggle pins and show limit errors", async () => {
  let pins: { agent_id: string; position: number; created_at: string }[] = [];
  let failWithLimit = false;
  const { writes } = mount(
    <ChatsWorkbench><ChatsPage /></ChatsWorkbench>,
    paths.chats(workspace.slug),
    (path, method, body) => {
      if (path === "/api/chats" && method === "GET") return Response.json({ chats: [], next_cursor: null });
      if (path === "/api/agents") return Response.json({ agents: [alphaAgent, betaAgent] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
      if (path === "/api/members") return Response.json({ members });
      if (path === "/api/chat/pinned-agents" && method === "GET") return Response.json({ pinned_agents: pins });
      if (path === "/api/chat/pinned-agents" && method === "POST") {
        if (failWithLimit) return failure("chat_pinned_agent_limit", 409);
        const agentId = (body as { agent_id: string }).agent_id;
        pins = [...pins, { agent_id: agentId, position: pins.length, created_at: time }];
        return Response.json(pins[pins.length - 1], { status: 201 });
      }
      if (path === `/api/chat/pinned-agents/${alphaAgent.id}` && method === "DELETE") {
        pins = pins.filter(p => p.agent_id !== alphaAgent.id);
        return new Response(null, { status: 204 });
      }
      return failure("unexpected", 500);
    },
  );

  fireEvent.click(await screen.findByRole("button", { name: t("chatNew") }));
  const picker = await screen.findByRole("dialog", { name: t("chatQuickPickerLabel") });

  const alphaRow = within(picker).getByRole("button", { name: alphaAgent.name }).closest("li")!;
  const betaRow = within(picker).getByRole("button", { name: betaAgent.name }).closest("li")!;

  const pinAlpha = within(alphaRow).getByRole("button", { name: t("chatPinAgentTitle") });
  expect(pinAlpha.getAttribute("aria-pressed")).toBe("false");
  fireEvent.click(pinAlpha);
  await waitFor(() => {
    expect(writes).toContainEqual({ path: "/api/chat/pinned-agents", method: "POST", body: { agent_id: alphaAgent.id } });
  });
  const unpinAlpha = await within(alphaRow).findByRole("button", { name: t("chatUnpinAgentTitle") });
  expect(unpinAlpha.getAttribute("aria-pressed")).toBe("true");

  // Limit error surfaces cleanly in the picker.
  failWithLimit = true;
  fireEvent.click(within(betaRow).getByRole("button", { name: t("chatPinAgentTitle") }));
  const limit = await within(picker).findByText(t("chatPinnedAgentLimitError"));
  const status = limit.closest('[role="status"]');
  expect(status?.getAttribute("aria-live")).toBe("polite");
  expect(status?.parentElement?.classList.contains("p-1.5")).toBe(true);
  expect(limit.closest(".overflow-y-auto")).toBeNull();

  // Unpinning succeeds.
  fireEvent.click(unpinAlpha);
  await waitFor(() => {
    expect(writes).toContainEqual({ path: `/api/chat/pinned-agents/${alphaAgent.id}`, method: "DELETE", body: undefined });
  });
});

test("NewChatDialog exposes pin/unpin controls on agent rows", async () => {
  let pins = [{ agent_id: alphaAgent.id, position: 0, created_at: time }];
  const { writes } = mount(
    <NewChatDialog onClose={() => undefined} />,
    paths.chats(workspace.slug),
    (path, method) => {
      if (path === "/api/agents") return Response.json({ agents: [alphaAgent, betaAgent] });
      if (path === "/api/agents/workload") return Response.json({ agents: [] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
      if (path === "/api/members") return Response.json({ members });
      if (path === "/api/chat/pinned-agents" && method === "GET") return Response.json({ pinned_agents: pins });
      if (path === `/api/chat/pinned-agents/${alphaAgent.id}` && method === "DELETE") {
        pins = [];
        return new Response(null, { status: 204 });
      }
      return failure("unexpected", 500);
    },
  );

  const unpin = await screen.findByRole("button", { name: t("chatUnpinAgentTitle") });
  fireEvent.click(unpin);
  await waitFor(() => {
    expect(writes).toContainEqual({ path: `/api/chat/pinned-agents/${alphaAgent.id}`, method: "DELETE", body: undefined });
  });
});

test("AgentDetailPage shows pin/unpin action for active agents and hides it for archived agents", async () => {
  let pins: { agent_id: string; position: number; created_at: string }[] = [];
  const { writes, unmount } = mount(
    <AgentDetailPage id={alphaAgent.id} />,
    paths.agent(workspace.slug, alphaAgent.id),
    (path, method, body) => {
      if (path === `/api/agents/${alphaAgent.id}`) return Response.json(alphaAgent);
      if (path === `/api/agents/${alphaAgent.id}/skills`) return Response.json({ skills: [] });
      if (path === `/api/agents/${alphaAgent.id}/mcp-servers`) return Response.json({ mcp_servers: [] });
      if (path === `/api/agents/${alphaAgent.id}/private-mcp-servers`) return Response.json({ private_mcp_servers: [] });
      if (path === `/api/agents/${alphaAgent.id}/plugins`) return Response.json({ plugins: [] });
      if (path === "/api/agents/workload") return Response.json({ agents: [] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
      if (path === "/api/members") return Response.json({ members });
      if (path === "/api/runs") return Response.json({ runs: [], next_cursor: null });
      if (path === "/api/messaging-channels") return Response.json({ channels: [] });
      if (path === "/api/chat/pinned-agents" && method === "GET") return Response.json({ pinned_agents: pins });
      if (path === "/api/chat/pinned-agents" && method === "POST") {
        pins = [{ agent_id: (body as { agent_id: string }).agent_id, position: 0, created_at: time }];
        return Response.json(pins[0], { status: 201 });
      }
      if (path === `/api/chat/pinned-agents/${alphaAgent.id}` && method === "DELETE") {
        pins = [];
        return new Response(null, { status: 204 });
      }
      return failure("unexpected", 500);
    },
  );

  const pinButton = await screen.findByRole("button", { name: t("chatPinAgentTitle") });
  expect(pinButton.getAttribute("aria-pressed")).toBe("false");
  fireEvent.click(pinButton);
  await waitFor(() => {
    expect(writes).toContainEqual({ path: "/api/chat/pinned-agents", method: "POST", body: { agent_id: alphaAgent.id } });
  });
  const unpinButton = await screen.findByRole("button", { name: t("chatUnpinAgentTitle") });
  expect(unpinButton.getAttribute("aria-pressed")).toBe("true");
  unmount();

  mount(
    <AgentDetailPage id={archivedBot.id} />,
    paths.agent(workspace.slug, archivedBot.id),
    (path) => {
      if (path === `/api/agents/${archivedBot.id}`) return Response.json(archivedBot);
      if (path === `/api/agents/${archivedBot.id}/skills`) return Response.json({ skills: [] });
      if (path === `/api/agents/${archivedBot.id}/mcp-servers`) return Response.json({ mcp_servers: [] });
      if (path === `/api/agents/${archivedBot.id}/private-mcp-servers`) return Response.json({ private_mcp_servers: [] });
      if (path === `/api/agents/${archivedBot.id}/plugins`) return Response.json({ plugins: [] });
      if (path === "/api/agents/workload") return Response.json({ agents: [] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
      if (path === "/api/members") return Response.json({ members });
      if (path === "/api/runs") return Response.json({ runs: [], next_cursor: null });
      if (path === "/api/messaging-channels") return Response.json({ channels: [] });
      if (path === "/api/chat/pinned-agents") return Response.json({ pinned_agents: [] });
      return failure("unexpected", 500);
    },
  );

  await screen.findByRole("heading", { name: archivedBot.name });
  expect(screen.queryByRole("button", { name: t("chatPinAgentTitle") })).toBeNull();
});

test("QuickChatDrawer shows pinned agents bar in picker mode and starts a chat inside the drawer", async () => {
  const selectChat = vi.fn();
  const { writes } = mount(
    <QuickChatDrawer
      quickChat={{
        open: true,
        chatId: undefined,
        preselectedAgentId: undefined,
        targetChief: false,
        pendingPrefill: undefined,
        anchorRight: undefined,
        openDrawer: vi.fn(),
        toggleDrawer: vi.fn(),
        startNewChat: vi.fn(),
        toggleChat: vi.fn(),
        closeDrawer: vi.fn(),
        selectChat,
        clearTargetChief: vi.fn(),
        consumePrefill: vi.fn(),
      }}
    />,
    paths.issues(workspace.slug),
    (path, method, body) => {
      if (path === "/api/chats" && method === "GET") return Response.json({ chats: [], next_cursor: null });
      if (path === "/api/agents") return Response.json({ agents: [alphaAgent, betaAgent] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
      if (path === "/api/members") return Response.json({ members });
      if (path === "/api/chat/pinned-agents" && method === "GET") {
        return Response.json({ pinned_agents: [{ agent_id: betaAgent.id, position: 0, created_at: time }] });
      }
      if (path === "/api/chats" && method === "POST") {
        return Response.json({
          chat: {
            id: "chat-quick-1",
            workspace_id: workspace.id,
            owner_user_id: "alice",
            agent_id: (body as { agent_id: string }).agent_id,
            title: "",
            next_turn_seq: 1,
            pending_draft_recovery: null,
            archived_at: null,
            created_at: time,
            updated_at: time,
          },
        }, { status: 201 });
      }
      return failure("unexpected", 500);
    },
  );

  const bar = await screen.findByRole("region", { name: t("chatPinnedAgentsLabel") });
  fireEvent.click(within(bar).getByRole("button", { name: t("chatPinnedAgentStart", { name: betaAgent.name }) }));
  await waitFor(() => {
    expect(writes).toContainEqual({ path: "/api/chats", method: "POST", body: { agent_id: betaAgent.id } });
  });
  expect(selectChat).toHaveBeenCalledWith("chat-quick-1");
});

test("the new-chat shortcut opens the picker beside an open chat and Escape returns focus to where it was", async () => {
  const { navigation } = mount(
    <ChatsWorkbench><button type="button">Chat composer</button></ChatsWorkbench>,
    paths.chat(workspace.slug, "chat-1"),
    (path, method) => {
      if (path === "/api/chats" && method === "GET") return Response.json({ chats: [], next_cursor: null });
      if (path === "/api/agents") return Response.json({ agents: [alphaAgent] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtimeMac] });
      if (path === "/api/members") return Response.json({ members });
      if (path === "/api/chat/pinned-agents" && method === "GET") return Response.json({ pinned_agents: [] });
      return failure("unexpected", 500);
    },
  );

  const composer = await screen.findByRole("button", { name: "Chat composer" });
  composer.focus();
  fireEvent.keyDown(window, { key: "J", metaKey: true, shiftKey: true });
  const picker = await screen.findByRole("dialog", { name: t("chatQuickPickerLabel") });
  expect(navigation.push).not.toHaveBeenCalled();
  await waitFor(() => expect(document.activeElement).toBe(within(picker).getByRole("searchbox")));

  fireEvent.keyDown(document, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("dialog", { name: t("chatQuickPickerLabel") })).toBeNull());
  expect(document.activeElement).toBe(composer);
  expect(navigation.push).not.toHaveBeenCalled();
});
