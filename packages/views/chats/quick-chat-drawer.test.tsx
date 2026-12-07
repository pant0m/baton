import { createApiClient, paths } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AppShell } from "../layout/app-shell";
import { ChatsWorkbench } from "./chats-page";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { failure } from "../settings/settings-test-support";
import { activeAgent, me, setup, workspace } from "../test-support";

afterEach(() => {
  vi.unstubAllGlobals();
});

const time = "2026-11-27T01:00:00Z";
const runtime = {
  id: "rt-mac", workspace_id: workspace.id, owner_user_id: "bob", machine_id: "machine-mac", machine_name: "Mac mini",
  cli_kind: "claude", cli_version: "2.1.0", max_concurrency: 2, boot_id: "boot-1", generation: 1,
  last_heartbeat_at: time, created_at: time, updated_at: time, online: true,
};
const coder = { ...activeAgent, id: "agent-coder", name: "Coder Bot", runtime_id: runtime.id };
const writer = { ...activeAgent, id: "agent-writer", name: "Writer Bot", runtime_id: runtime.id };
const members = [
  { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
  { user_id: "bob", name: "Bob", email: "bob@example.test", role: "admin" },
];

function wireChat(overrides: Record<string, unknown> = {}) {
  return {
    id: "chat-1", workspace_id: workspace.id, owner_user_id: "alice", agent_id: coder.id, title: "Release notes",
    next_turn_seq: 1, pending_draft_recovery: null, archived_at: null, created_at: time, updated_at: time, ...overrides,
  };
}

function wireMessage(overrides: Record<string, unknown> = {}) {
  return {
    id: "msg-1", workspace_id: workspace.id, chat_id: "chat-1", turn_seq: 1, role: "user", author_type: "member",
    author_id: "alice", body: "hello", run_id: "run-1", steered_run_id: null, status: "committed",
    created_at: time, updated_at: time, ...overrides,
  };
}

function wireRun(overrides: Record<string, unknown> = {}) {
  return {
    id: "run-1", workspace_id: workspace.id, scope: "chat", issue_id: null, chat_id: "chat-1", squad_id: null,
    agent_id: coder.id, runtime_id: runtime.id, trigger_kind: "chat", triggered_by_type: "member", triggered_by_id: "alice",
    status: "running", attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "", steerable: true,
    run_mode: "rpc", claimed_at: time, started_at: time, finished_at: null, last_heartbeat_at: time,
    created_at: time, updated_at: time, ...overrides,
  };
}

type Detail = { chat: ReturnType<typeof wireChat>; messages: unknown[]; active_run: unknown; queued_runs: unknown[] };

function mountShell(pathname: string, options: {
  chats?: ReturnType<typeof wireChat>[];
  details?: Record<string, Detail>;
  events?: unknown[];
  respond?: (path: string, method: string, body: unknown) => Response | undefined;
} = {}) {
  const writes: { path: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
    const { pathname: path } = new URL(String(url));
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method !== "GET") writes.push({ path, method, body });
    const custom = options.respond?.(path, method, body);
    if (custom) return custom;
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/agents") return Response.json({ agents: [coder, writer] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === "/api/members") return Response.json({ members });
    if (path === "/api/chats" && method === "GET") return Response.json({ chats: options.chats ?? [], next_cursor: null });
    if (path.endsWith("/events")) {
      const events = (options.events ?? []).map((event, index) => ({ ...(event as object), seq: index + 1 }));
      return Response.json({ events, has_more: false, next_after_seq: events.length });
    }
    const detail = options.details?.[path.replace("/api/chats/", "")];
    if (detail && method === "GET") return Response.json({ ...detail, pending_draft_recovery: null });
    return failure("unexpected", 500);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    writes,
    fetch,
    ...setup(
      <AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>,
      { api, cachedMe: me, navigation: { pathname } },
    ),
  };
}

const launcher = () => screen.queryByRole("button", { name: t("quickChatLauncher") });
const drawer = () => screen.queryByRole("region", { name: t("quickChatTitle") });
const findDrawer = () => screen.findByRole("region", { name: t("quickChatTitle") });

/** Opens the drawer's chat switcher and picks a chat by its title. */
async function switchChat(panel: HTMLElement, title: string) {
  const switcher = await within(panel).findByRole("combobox", { name: t("quickChatSwitchLabel") });
  fireEvent.click(switcher);
  const list = within(panel).getByRole("listbox", { name: t("quickChatSwitchLabel") });
  fireEvent.click(await within(list).findByRole("option", { name: new RegExp(`^${title}`, "u") }));
}

test("the floating launcher, ⌘J and Ctrl+J toggle the drawer, Escape closes it, and /chats keeps them out of the way", async () => {
  const { fetch, unmount } = mountShell(paths.issues(workspace.slug));
  await screen.findByText("content");
  const button = launcher()!;
  expect(button.getAttribute("aria-keyshortcuts")).toBe("Meta+J Control+J");
  // The launcher may load counts, while the drawer fetches the chat list on open.
  expect(fetch.mock.calls.some(([url]) => new URL(String(url)).pathname === "/api/chats")).toBe(false);

  fireEvent.click(button);
  const panel = await findDrawer();
  expect(document.activeElement).toBe(panel);
  expect(launcher()).toBeNull();
  expect(await within(panel).findByText(t("quickChatPickerHeading"))).toBeTruthy();
  fireEvent.keyDown(panel, { key: "Escape" });
  expect(drawer()).toBeNull();
  expect(document.activeElement).toBe(launcher());

  fireEvent.keyDown(window, { key: "j" });
  expect(drawer()).toBeNull();
  fireEvent.keyDown(window, { key: "j", metaKey: true });
  expect(await findDrawer()).toBeTruthy();
  fireEvent.keyDown(window, { key: "J", ctrlKey: true });
  expect(drawer()).toBeNull();
  fireEvent.keyDown(window, { key: "j", ctrlKey: true });
  fireEvent.click(within(await findDrawer()).getByRole("button", { name: t("quickChatClose") }));
  expect(drawer()).toBeNull();
  unmount();

  for (const pathname of [paths.chats(workspace.slug), paths.chat(workspace.slug, "chat-1")]) {
    const mounted = mountShell(pathname);
    await screen.findByText("content");
    expect(launcher()).toBeNull();
    fireEvent.keyDown(window, { key: "j", metaKey: true });
    expect(drawer()).toBeNull();
    mounted.unmount();
  }
});

test("starting a chat inside the drawer streams the reply in place without leaving the page", async () => {
  const created = wireChat({ id: "chat-new", title: "Ship it" });
  let detail: Detail = { chat: created, messages: [], active_run: null, queued_runs: [] };
  const events = [{
    kind: "message",
    payload: { type: "delta", delta: "Streaming in the drawer" },
    created_at: time,
  }];
  const { writes, navigation, client } = mountShell(paths.issues(workspace.slug), {
    events,
    details: { get "chat-new"() { return detail; } },
    respond: (path, method, body) => {
      if (path === "/api/chats" && method === "POST") return Response.json({ chat: created }, { status: 201 });
      if (path === "/api/chats/chat-new/messages" && method === "POST") {
        const message = wireMessage({ id: "m-user", chat_id: "chat-new", body: (body as { body: string }).body, run_id: "run-1" });
        detail = { ...detail, messages: [message], active_run: wireRun({ chat_id: "chat-new" }) };
        return Response.json({ message, run: wireRun({ chat_id: "chat-new" }), run_input: null }, { status: 201 });
      }
    },
  });
  await screen.findByText("content");
  fireEvent.keyDown(window, { key: "j", metaKey: true });
  const panel = await findDrawer();
  const start = await within(panel).findByRole("button", { name: t("chatLaunchpadStartWith", { name: "Coder Bot" }) });
  const card = start.closest("li")!;
  expect(within(card).getByText("claude")).toBeTruthy();
  expect(await within(card).findByText(t("chatExecutorBadge", { machine: "Mac mini", owner: "Bob" }))).toBeTruthy();

  fireEvent.change(within(panel).getByLabelText(t("chatCreateTitleLabel")), { target: { value: "Ship it" } });
  fireEvent.click(start);
  expect(await within(panel).findByRole("heading", { name: "Ship it" })).toBeTruthy();
  expect(writes).toEqual([{ path: "/api/chats", method: "POST", body: { agent_id: coder.id, title: "Ship it" } }]);
  expect(within(panel).getByText(t("chatExecutorBadge", { machine: "Mac mini", owner: "Bob" }))).toBeTruthy();

  const composer = within(panel).getByLabelText(t("chatComposerLabel"));
  fireEvent.change(composer, { target: { value: "Draft the changelog" } });
  fireEvent.click(within(panel).getByRole("button", { name: t("chatSend") }));
  expect(await within(panel).findByText("Streaming in the drawer")).toBeTruthy();
  expect(within(panel).getByText("Draft the changelog")).toBeTruthy();
  expect(within(panel).getByRole("button", { name: t("chatStop") }).closest("form")).toBeTruthy();

  detail = {
    ...detail,
    active_run: null,
    messages: [
      ...detail.messages,
      wireMessage({ id: "m-agent", chat_id: "chat-new", turn_seq: 2, role: "assistant", author_type: "agent", author_id: coder.id, body: "Changelog drafted" }),
    ],
  };
  await act(async () => { await client.invalidateQueries(); });
  expect(await within(panel).findByText("Changelog drafted")).toBeTruthy();
  expect(within(panel).queryByRole("button", { name: t("chatStop") })).toBeNull();
  expect(navigation.push).not.toHaveBeenCalled();
});

test("after a message is sent focus returns to the input, so Escape closes the drawer and focus goes back to the opener", async () => {
  const first = wireChat();
  let release: (() => void) | undefined;
  mountShell(paths.issues(workspace.slug), {
    chats: [first],
    details: { "chat-1": { chat: first, messages: [], active_run: null, queued_runs: [] } },
    respond: (path, method, body) => {
      if (path !== "/api/chats/chat-1/messages" || method !== "POST") return undefined;
      return new Promise<Response>(resolve => {
        release = () => resolve(Response.json({
          message: wireMessage({ body: (body as { body: string }).body }), run: wireRun({ status: "queued" }), run_input: null,
        }, { status: 201 }));
      }) as unknown as Response;
    },
  });
  await screen.findByText("content");
  const opener = launcher()!;
  fireEvent.click(opener);
  const panel = await findDrawer();
  await switchChat(panel, "Release notes");
  const composer = await within(panel).findByLabelText(t("chatComposerLabel"));
  composer.focus();
  // Browsers drop focus to the body when the focused control becomes disabled; jsdom does not.
  new MutationObserver(() => { if (composer instanceof HTMLTextAreaElement && composer.disabled) composer.blur(); })
    .observe(composer, { attributes: true, attributeFilter: ["disabled"] });
  fireEvent.change(composer, { target: { value: "ping" } });
  fireEvent.keyDown(composer, { key: "Enter" });
  await waitFor(() => expect(release).toBeDefined());
  await act(async () => { release!(); });
  await waitFor(() => expect(within(panel).getByLabelText(t("chatComposerLabel"))).toHaveProperty("disabled", false));
  expect(document.activeElement).toBe(within(panel).getByLabelText(t("chatComposerLabel")));
  fireEvent.keyDown(document.activeElement!, { key: "Escape" });
  expect(drawer()).toBeNull();
  expect(document.activeElement).toBe(launcher());
});

test("the drawer switches between recent chats and hands off to the full chat page", async () => {
  const first = wireChat();
  const second = wireChat({ id: "chat-2", title: "Weekly sync", agent_id: writer.id });
  const { navigation } = mountShell(paths.projects(workspace.slug), {
    chats: [first, second],
    details: {
      "chat-1": { chat: first, messages: [wireMessage({ body: "First transcript" })], active_run: null, queued_runs: [] },
      "chat-2": { chat: second, messages: [wireMessage({ id: "m-2", chat_id: "chat-2", body: "Second transcript" })], active_run: null, queued_runs: [] },
    },
  });
  await screen.findByText("content");
  fireEvent.click(launcher()!);
  const panel = await findDrawer();
  await switchChat(panel, "Release notes");
  expect(await within(panel).findByText("First transcript")).toBeTruthy();
  const switcher = within(panel).getByRole("combobox", { name: t("quickChatSwitchLabel") });
  expect((switcher as HTMLInputElement).value).toBe("Release notes");
  // Typing narrows the list to matching chats.
  fireEvent.change(switcher, { target: { value: "weekly" } });
  expect(within(within(panel).getByRole("listbox")).getAllByRole("option").map(option => option.textContent)).toEqual([
    expect.stringMatching(/^Weekly sync/u),
  ]);
  fireEvent.keyDown(switcher, { key: "Escape" });
  await switchChat(panel, "Weekly sync");
  expect(await within(panel).findByText("Second transcript")).toBeTruthy();
  expect(within(panel).queryByText("First transcript")).toBeNull();
  expect((switcher as HTMLInputElement).value).toBe("Weekly sync");

  fireEvent.click(within(panel).getByRole("button", { name: t("quickChatNew") }));
  expect(await within(panel).findByText(t("quickChatPickerHeading"))).toBeTruthy();
  await switchChat(panel, "Weekly sync");
  const full = await within(panel).findByRole("link", { name: t("quickChatOpenFull") });
  expect(full.getAttribute("href")).toBe(paths.chat(workspace.slug, "chat-2"));
  fireEvent.click(full);
  expect(navigation.push).toHaveBeenCalledWith(paths.chat(workspace.slug, "chat-2"));
  await waitFor(() => expect(drawer()).toBeNull());
});

test("Shift+⌘J and Shift+Ctrl+J start a new chat in the drawer, and close it when it already shows one", async () => {
  const first = wireChat();
  mountShell(paths.issues(workspace.slug), {
    chats: [first],
    details: { "chat-1": { chat: first, messages: [wireMessage({ body: "First transcript" })], active_run: null, queued_runs: [] } },
  });
  await screen.findByText("content");

  fireEvent.keyDown(window, { key: "J", metaKey: true, shiftKey: true });
  const panel = await findDrawer();
  expect(await within(panel).findByText(t("quickChatPickerHeading"))).toBeTruthy();
  fireEvent.keyDown(window, { key: "J", ctrlKey: true, shiftKey: true });
  expect(drawer()).toBeNull();

  // An open drawer showing a chat switches to a new one instead of closing.
  fireEvent.keyDown(window, { key: "j", metaKey: true });
  const reopened = await findDrawer();
  await switchChat(reopened, "Release notes");
  expect(await within(reopened).findByText("First transcript")).toBeTruthy();
  fireEvent.keyDown(window, { key: "J", metaKey: true, shiftKey: true });
  expect(await within(reopened).findByText(t("quickChatPickerHeading"))).toBeTruthy();
  expect(within(reopened).queryByText("First transcript")).toBeNull();
});

test("on the chat pages Shift+⌘J opens the new-chat picker in the list without leaving the open chat, and the shortcut sheet lists it", async () => {
  const { navigation } = setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>
      <ChatsWorkbench><p>content</p></ChatsWorkbench>
    </AppShell></WorkspaceGuard></AuthGuard>,
    { api: createApiClient({ baseUrl: "https://baton.test", fetch: vi.fn<typeof globalThis.fetch>(async url => {
      const path = new URL(String(url)).pathname;
      if (path === "/api/agents") return Response.json({ agents: [coder] });
      if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
      if (path === "/api/members") return Response.json({ members });
      if (path === "/api/pins") return Response.json({ pins: [] });
      if (path === "/api/chats") return Response.json({ chats: [], next_cursor: null });
      return failure("unexpected", 500);
    }), getWorkspaceId: () => workspace.id }), cachedMe: me, navigation: { pathname: paths.chat(workspace.slug, "chat-1") } },
  );
  await screen.findByText("content");
  fireEvent.keyDown(window, { key: "J", metaKey: true, shiftKey: true });
  expect(await screen.findByRole("dialog", { name: t("chatQuickPickerLabel") })).toBeTruthy();
  expect(navigation.push).not.toHaveBeenCalled();
  expect(drawer()).toBeNull();

  fireEvent.keyDown(screen.getByRole("dialog", { name: t("chatQuickPickerLabel") }), { key: "Escape" });
  fireEvent.keyDown(document.body, { key: "?", shiftKey: true });
  const sheet = await screen.findByRole("dialog", { name: t("shortcutsDialogTitle") });
  const row = within(sheet).getByText(t("shortcutGlobalNewChat")).parentElement!;
  expect(row.textContent).toContain("J");
});

test("the command palette opens the quick-chat drawer", async () => {
  mountShell(paths.issues(workspace.slug), {
    respond: path => {
      if (["/api/projects", "/api/skills", "/api/squads", "/api/statuses"].includes(path)) {
        return Response.json({ projects: [], skills: [], squads: [], statuses: [] });
      }
    },
  });
  await screen.findByText("content");
  fireEvent.keyDown(window, { key: "k", metaKey: true });
  const palette = await screen.findByRole("dialog", { name: t("commandPaletteLabel") });
  fireEvent.change(within(palette).getByRole("combobox", { name: t("quickSearch") }), { target: { value: "快捷" } });
  fireEvent.click(within(palette).getByRole("option", { name: t("commandOpenQuickChat") }));
  expect(screen.queryByRole("dialog", { name: t("commandPaletteLabel") })).toBeNull();
  expect(await findDrawer()).toBeTruthy();
});

test("QuickChatDrawer omits redundant agent subline when chat title is empty", async () => {
  const untitled = wireChat({ id: "chat-untitled", title: "" });
  mountShell(paths.issues(workspace.slug), {
    chats: [untitled],
    details: {
      "chat-untitled": { chat: untitled, messages: [wireMessage({ chat_id: "chat-untitled", body: "Hello" })], active_run: null, queued_runs: [] },
    },
  });
  await screen.findByText("content");
  fireEvent.click(launcher()!);
  const panel = await findDrawer();
  await switchChat(panel, coder.name);
  const heading = await within(panel).findByRole("heading", { name: coder.name });
  const subheader = heading.closest("div.border-b")!;
  expect(within(subheader as HTMLElement).getAllByText(coder.name)).toHaveLength(1);
});

test("QuickChatDrawer shows a direct /agents CTA when no active agents exist", async () => {
  const { navigation } = mountShell(paths.issues(workspace.slug), {
    respond: path => {
      if (path === "/api/agents") return Response.json({ agents: [] });
    },
  });
  await screen.findByText("content");
  fireEvent.click(launcher()!);
  const panel = await findDrawer();
  const cta = await within(panel).findByRole("link", { name: t("quickChatEmptyGoAgents") });
  expect(cta.getAttribute("href")).toBe(paths.agents(workspace.slug));
  fireEvent.click(cta);
  expect(navigation.push).toHaveBeenCalledWith(paths.agents(workspace.slug));
});

test("QuickChatDrawer highlights the Chief of Staff quick-start card at the top", async () => {
  const chief = { ...coder, id: "agent-chief", name: "总管", is_chief_of_staff: true };
  const chiefChat = wireChat({ id: "chat-chief", agent_id: chief.id, title: "" });
  const { writes } = mountShell(paths.issues(workspace.slug), {
    details: {
      "chat-chief": { chat: chiefChat, messages: [], active_run: null, queued_runs: [] },
    },
    respond: (path, method) => {
      if (path === "/api/agents") return Response.json({ agents: [writer, chief] });
      if (path === "/api/chats" && method === "POST") return Response.json({ chat: chiefChat }, { status: 201 });
    },
  });
  await screen.findByText("content");
  fireEvent.click(launcher()!);
  const panel = await findDrawer();
  expect(await within(panel).findByText("与总管快速对话")).toBeTruthy();
  expect(within(panel).getByText("总控")).toBeTruthy();
  fireEvent.click(within(panel).getByRole("button", { name: t("quickChatChiefStart") }));
  await waitFor(() => expect(writes.some(write => write.path === "/api/chats" && write.method === "POST")).toBe(true));
  expect(writes.find(write => write.path === "/api/chats")?.body).toMatchObject({ agent_id: chief.id });
});
