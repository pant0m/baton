import { createApiClient, paths } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AppShell } from "./app-shell";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { failure } from "../settings/settings-test-support";
import { activeAgent, me, setup, workspace } from "../test-support";

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

const time = "2026-12-06T01:00:00Z";
const later = "2026-12-06T02:00:00Z";
const coder = { ...activeAgent, id: "agent-coder", name: "Coder Bot" };

function wireChat(id: string, title: string, overrides: Record<string, unknown> = {}) {
  return {
    id, workspace_id: workspace.id, owner_user_id: me.user.id, agent_id: coder.id, title,
    next_turn_seq: 1, pending_draft_recovery: null, archived_at: null, created_at: time, updated_at: time,
    running: false, unread: false, ...overrides,
  };
}

function workload(agentId: string, overrides: Record<string, unknown> = {}) {
  return { agent_id: agentId, online: true, queued: 0, running: 0, ...overrides };
}

type WireChat = ReturnType<typeof wireChat>;

function mountShell(pathname: string, options: {
  chats?: WireChat[];
  workload?: ReturnType<typeof workload>[];
  summary?: { unread_count: number; running_count: number };
} = {}) {
  const state = { chats: options.chats ?? [], summary: options.summary };
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
    const { pathname: path } = new URL(String(url));
    const method = init?.method ?? "GET";
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/agents") return Response.json({ agents: [coder] });
    if (path === "/api/agents/workload") return Response.json({ agents: options.workload ?? [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/members") return Response.json({ members: [] });
    if (path === "/api/chats/summary") {
      return Response.json(state.summary ?? {
        unread_count: state.chats.filter(chat => chat.unread).length,
        running_count: state.chats.filter(chat => chat.running).length,
      });
    }
    if (path === "/api/chats" && method === "GET") return Response.json({ chats: state.chats, next_cursor: null });
    const chat = state.chats.find(item => path === `/api/chats/${item.id}`);
    if (chat && method === "GET") {
      return Response.json({ chat, messages: [], active_run: null, queued_runs: [], pending_draft_recovery: null });
    }
    return failure("unexpected", 500);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const view = setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>,
    { api, cachedMe: me, navigation: { pathname } },
  );
  return { ...view, fetch, state };
}

const bar = () => screen.findByRole("region", { name: t("shellBarLabel") });
const drawer = () => screen.queryByRole("region", { name: t("quickChatTitle") });
const tabName = (title: string, status?: "replying" | "unread") => status
  ? t("quickChatTabName", { title, status: t(status === "replying" ? "quickChatTabReplying" : "quickChatTabUnread") })
  : title;

function rememberOpened(...chatIds: string[]) {
  localStorage.setItem("baton.quick-chat-tabs", JSON.stringify({
    state: { records: { [`${me.user.id}:${workspace.id}`]: { opened: chatIds, closed: [] } } },
    version: 0,
  }));
}

test("the left side counts working agents and tasks waiting for an offline runtime, with links to both", async () => {
  const { navigation } = mountShell(paths.issues(workspace.slug), {
    workload: [
      workload("a", { running: 2 }),
      workload("b", { running: 1, queued: 3 }),
      workload("c", { online: false, queued: 2 }),
      workload("d", { online: false }),
    ],
  });
  const region = await bar();
  const working = await within(region).findByRole("link", { name: t("shellBarAgentsWorking", { count: 2 }) });
  fireEvent.click(working);
  expect(navigation.push).toHaveBeenCalledWith(paths.issuesPreset(workspace.slug, "running"));
  fireEvent.click(within(region).getByRole("link", { name: t("shellBarRunsWaiting", { count: 2 }) }));
  expect(navigation.push).toHaveBeenCalledWith(paths.runtimes(workspace.slug));
});

test("hides the waiting count when every queued run has an online runtime", async () => {
  mountShell(paths.issues(workspace.slug), { workload: [workload("a", { queued: 4 })] });
  const region = await bar();
  await within(region).findByRole("link", { name: t("shellBarAgentsWorking", { count: 0 }) });
  expect(within(region).queryByRole("link", { name: /执行端|runtime/u })).toBeNull();
});

test("tabs show replying, unread and opened chats, and toggle or switch the drawer", async () => {
  rememberOpened("opened");
  mountShell(paths.issues(workspace.slug), {
    chats: [
      wireChat("running", "Release notes", { running: true }),
      wireChat("unread", "Bug triage", { unread: true }),
      wireChat("opened", "Roadmap"),
      wireChat("idle", "Old idea"),
    ],
  });
  const region = await bar();
  const tabs = await within(region).findByRole("group", { name: t("quickChatTitle") });
  await within(tabs).findByRole("button", { name: tabName("Roadmap") });
  expect(within(tabs).getAllByRole("button", { name: /^(?!关闭|Close)/u }).map(button => button.getAttribute("aria-label") ?? button.textContent))
    .toEqual([tabName("Roadmap"), tabName("Release notes", "replying"), tabName("Bug triage", "unread")]);
  expect(within(tabs).queryByRole("button", { name: tabName("Old idea") })).toBeNull();

  const releaseTab = within(tabs).getByRole("button", { name: tabName("Release notes", "replying") });
  expect(releaseTab.getAttribute("title")).toBe(tabName("Release notes", "replying"));
  fireEvent.click(releaseTab);
  expect(await screen.findByRole("heading", { name: "Release notes" })).toBeTruthy();
  expect(releaseTab.getAttribute("aria-expanded")).toBe("true");

  fireEvent.click(within(tabs).getByRole("button", { name: tabName("Bug triage", "unread") }));
  expect(await screen.findByRole("heading", { name: "Bug triage" })).toBeTruthy();
  expect(releaseTab.getAttribute("aria-expanded")).toBe("false");

  fireEvent.click(within(tabs).getByRole("button", { name: tabName("Bug triage", "unread") }));
  await waitFor(() => expect(drawer()).toBeNull());
});

test("opening a chat in the drawer adds a tab, Escape hands focus back to the tab", async () => {
  mountShell(paths.issues(workspace.slug), { chats: [wireChat("a", "Alpha", { unread: true })] });
  const region = await bar();
  const tab = await within(region).findByRole("button", { name: tabName("Alpha", "unread") });
  fireEvent.click(tab);
  const panel = await screen.findByRole("region", { name: t("quickChatTitle") });
  fireEvent.keyDown(panel, { key: "Escape" });
  expect(drawer()).toBeNull();
  expect(document.activeElement).toBe(tab);
  const saved = JSON.parse(localStorage.getItem("baton.quick-chat-tabs") ?? "{}") as { state: { records: Record<string, { opened: string[] }> } };
  expect(saved.state.records[`${me.user.id}:${workspace.id}`]?.opened).toEqual(["a"]);
});

test("a closed tab comes back when the chat gets a new reply", async () => {
  rememberOpened("a");
  const { client, state } = mountShell(paths.issues(workspace.slug), { chats: [wireChat("a", "Alpha")] });
  const region = await bar();
  await within(region).findByRole("button", { name: tabName("Alpha") });
  fireEvent.click(within(region).getByRole("button", { name: t("quickChatTabClose", { title: "Alpha" }) }));
  await waitFor(() => expect(within(region).queryByRole("button", { name: tabName("Alpha") })).toBeNull());

  state.chats = [wireChat("a", "Alpha", { unread: true, updated_at: later })];
  await act(() => client.invalidateQueries());
  expect(await within(region).findByRole("button", { name: tabName("Alpha", "unread") })).toBeTruthy();
});

test("tabs opened or closed in another window of the same browser follow without a reload", async () => {
  rememberOpened("a");
  mountShell(paths.issues(workspace.slug), { chats: [wireChat("a", "Alpha"), wireChat("b", "Beta")] });
  const region = await bar();
  await within(region).findByRole("button", { name: tabName("Alpha") });
  expect(within(region).queryByRole("button", { name: tabName("Beta") })).toBeNull();

  // Another window saved its record: the storage event reaches this one.
  const announce = () => act(() => {
    window.dispatchEvent(new StorageEvent("storage", { key: "baton.quick-chat-tabs", storageArea: localStorage }));
  });
  rememberOpened("a", "b");
  announce();
  expect(await within(region).findByRole("button", { name: tabName("Beta") })).toBeTruthy();

  localStorage.setItem("baton.quick-chat-tabs", JSON.stringify({
    state: { records: { [`${me.user.id}:${workspace.id}`]: {
      opened: ["b"], closed: [{ chatId: "a", updatedAt: time, running: false, unread: false }],
    } } },
    version: 0,
  }));
  announce();
  await waitFor(() => expect(within(region).queryByRole("button", { name: tabName("Alpha") })).toBeNull());
  expect(within(region).getByRole("button", { name: tabName("Beta") })).toBeTruthy();
});

test("tabs that do not fit move into the overflow menu", async () => {
  vi.stubGlobal("ResizeObserver", class {
    constructor(private readonly callback: ResizeObserverCallback) {}
    observe(target: Element) {
      this.callback([{ target, contentRect: { width: 200 } } as unknown as ResizeObserverEntry], this as unknown as ResizeObserver);
    }
    disconnect() {}
  });
  rememberOpened("a", "b", "c");
  mountShell(paths.issues(workspace.slug), { chats: [wireChat("a", "Alpha"), wireChat("b", "Beta"), wireChat("c", "Gamma")] });
  const region = await bar();
  await within(region).findByRole("button", { name: tabName("Alpha") });
  expect(within(region).queryByRole("button", { name: tabName("Beta") })).toBeNull();
  fireEvent.click(within(region).getByRole("button", { name: t("quickChatTabsMore", { count: 2 }) }));
  const menu = await screen.findByRole("menu", { name: t("quickChatTabsMore", { count: 2 }) });
  fireEvent.click(within(menu).getByRole("menuitem", { name: /Gamma/u }));
  expect(await screen.findByRole("heading", { name: "Gamma" })).toBeTruthy();
  // The drawer's chat takes the last visible slot.
  expect(within(region).getByRole("button", { name: tabName("Gamma") })).toBeTruthy();
});

test("the history menu lists recent chats with their state and leads to the chats page", async () => {
  const { navigation } = mountShell(paths.issues(workspace.slug), {
    chats: [wireChat("a", "Alpha", { running: true }), wireChat("b", "Beta")],
  });
  const region = await bar();
  fireEvent.click(within(region).getByRole("button", { name: t("quickChatHistory") }));
  const menu = await screen.findByRole("menu", { name: t("quickChatHistory") });
  expect(await within(menu).findByRole("menuitem", { name: new RegExp(`Alpha.*${t("quickChatTabReplying")}`, "u") })).toBeTruthy();
  fireEvent.click(within(menu).getByRole("menuitem", { name: "Beta" }));
  expect(await screen.findByRole("heading", { name: "Beta" })).toBeTruthy();
  // Escape hands focus back to the history button that opened the drawer, not to the menu row that is gone.
  fireEvent.keyDown(await screen.findByRole("region", { name: t("quickChatTitle") }), { key: "Escape" });
  expect(drawer()).toBeNull();
  expect(document.activeElement).toBe(within(region).getByRole("button", { name: t("quickChatHistory") }));

  fireEvent.click(within(region).getByRole("button", { name: t("quickChatHistory") }));
  fireEvent.click(within(await screen.findByRole("menu", { name: t("quickChatHistory") })).getByRole("menuitem", { name: t("quickChatAllChats") }));
  expect(navigation.push).toHaveBeenCalledWith(paths.chats(workspace.slug));
});

test("the history menu says there are no chats instead of opening bare", async () => {
  mountShell(paths.issues(workspace.slug));
  const region = await bar();
  fireEvent.click(within(region).getByRole("button", { name: t("quickChatHistory") }));
  const menu = await screen.findByRole("menu", { name: t("quickChatHistory") });
  expect(await within(menu).findByText(t("quickChatHistoryEmpty"))).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("quickChatAllChats") })).toBeTruthy();
});

test("the new chat button opens the agent picker like Shift+Cmd+J", async () => {
  mountShell(paths.issues(workspace.slug));
  const region = await bar();
  const button = within(region).getByRole("button", { name: t("quickChatNew") });
  expect(button.getAttribute("aria-keyshortcuts")).toBe("Meta+Shift+J Control+Shift+J");
  fireEvent.click(button);
  expect(await screen.findByText(t("quickChatPickerHeading"))).toBeTruthy();
  fireEvent.click(button);
  await waitFor(() => expect(drawer()).toBeNull());
});

test("the chats page keeps the status but drops the quick chat half", async () => {
  rememberOpened("a");
  mountShell(paths.chats(workspace.slug), { chats: [wireChat("a", "Alpha")], workload: [workload("x", { running: 1 })] });
  const region = await bar();
  expect(await within(region).findByRole("link", { name: t("shellBarAgentsWorking", { count: 1 }) })).toBeTruthy();
  expect(within(region).queryByRole("button", { name: t("quickChatNew") })).toBeNull();
  expect(within(region).queryByRole("button", { name: t("quickChatHistory") })).toBeNull();
  expect(within(region).queryByRole("group", { name: t("quickChatTitle") })).toBeNull();
});

test("the chat list is not loaded while nothing is replying, unread or remembered", async () => {
  const { fetch } = mountShell(paths.issues(workspace.slug), { summary: { unread_count: 0, running_count: 0 } });
  await bar();
  await waitFor(() => expect(fetch.mock.calls.some(([url]) => new URL(String(url)).pathname === "/api/chats/summary")).toBe(true));
  expect(fetch.mock.calls.some(([url]) => new URL(String(url)).pathname === "/api/chats")).toBe(false);
});
