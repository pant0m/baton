import { createApiClient, paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, me, setup, workspace } from "../test-support";
import { ChatDetailPage } from "./chat-detail-page";
import { ChatsPage, ChatsWorkbench } from "./chats-page";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const time = "2026-11-30T01:00:00Z";
const runtime = {
  id: "rt-1", workspace_id: workspace.id, owner_user_id: "alice", machine_id: "m1", machine_name: "Studio",
  cli_kind: "claude", cli_version: "2.1.0", max_concurrency: 2, boot_id: "b1", generation: 1,
  last_heartbeat_at: time, created_at: time, updated_at: time, online: true,
};
const agent = { ...activeAgent, id: "agent-1", name: "Engineer", runtime_id: runtime.id };
const members = [
  { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
  { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" },
];

function mountChats(node: React.ReactNode, respond: (url: URL, method: string, body: unknown) => Response | Promise<Response> | undefined) {
  const requests: { url: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    requests.push({ url: url.pathname + url.search, method, body });
    const custom = respond(url, method, body);
    if (custom) return custom;
    if (url.pathname === "/api/agents") return Response.json({ agents: [agent] });
    if (url.pathname === "/api/agents/workload") return Response.json({ workload: [] });
    if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (url.pathname === "/api/members") return Response.json({ members });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    requests,
    ...setup(
      <AuthGuard><WorkspaceGuard slug={workspace.slug}>{node}</WorkspaceGuard></AuthGuard>,
      { api, cachedMe: me, navigation: { pathname: paths.chats(workspace.slug) } },
    ),
  };
}

test("chat list filters by visibility, displays shared badge, and NewChatDialog creates workspace-shared chats", async () => {
  const sharedChat = {
    id: "chat-shared", workspace_id: workspace.id, owner_user_id: "bob", agent_id: agent.id, title: "Sprint planning",
    visibility: "workspace", auto_mode: false, next_turn_seq: 1, pending_draft_recovery: null, archived_at: null,
    created_at: time, updated_at: time,
  };
  const { requests } = mountChats(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, (url, method, body) => {
    if (url.pathname === "/api/chats" && method === "GET") {
      return Response.json({ chats: [sharedChat], next_cursor: null });
    }
    if (url.pathname === "/api/chats" && method === "POST") {
      const payload = body as { agent_id: string; title?: string; visibility?: string };
      return Response.json({
        chat: {
          ...sharedChat, id: "chat-created", title: payload.title ?? "", visibility: payload.visibility ?? "private",
        },
      }, { status: 201 });
    }
  });

  const sharedLink = await screen.findByRole("link", { name: "Sprint planning" });
  expect(within(sharedLink.closest("li")!).getByText(t("chatVisibilityWorkspaceBadge"))).toBeTruthy();

  // Switch visibility filter to "团队共享".
  fireEvent.click(screen.getByRole("button", { name: t("chatFilters") }));
  fireEvent.click(screen.getByRole("button", { name: t("chatVisibilityWorkspace") }));
  await waitFor(() => expect(requests.some(r => r.url === "/api/chats?include_archived=false&visibility=workspace")).toBe(true));

  // Create a workspace-shared chat via NewChatDialog.
  fireEvent.click(screen.getByRole("button", { name: t("chatNew") }));
  fireEvent.click(screen.getByRole("button", { name: t("chatQuickPickerAdvanced") }));
  const dialog = await screen.findByRole("dialog", { name: t("chatCreateTitle") });
  fireEvent.click(within(dialog).getByLabelText(new RegExp(t("chatVisibilityWorkspace"))));
  fireEvent.click(within(dialog).getByRole("button", { name: t("chatCreateSubmit") }));

  await waitFor(() => expect(requests).toContainEqual({
    url: "/api/chats",
    method: "POST",
    body: { agent_id: agent.id, visibility: "workspace" },
  }));
});

test("a chat created from the quick picker opens after the picker is dismissed", async () => {
  let finish!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const { requests, navigation } = mountChats(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, (url, method) => {
    if (url.pathname === "/api/chats") return method === "POST" ? pending : Response.json({ chats: [], next_cursor: null });
  });

  fireEvent.click(await screen.findByRole("button", { name: t("chatNew") }));
  const picker = screen.getByRole("dialog", { name: t("chatQuickPickerLabel") });
  fireEvent.click(await within(picker).findByRole("button", { name: agent.name }));
  await waitFor(() => expect(requests).toContainEqual({
    url: "/api/chats", method: "POST", body: { agent_id: agent.id },
  }));
  fireEvent.keyDown(picker, { key: "Escape" });
  expect(screen.queryByRole("dialog", { name: t("chatQuickPickerLabel") })).toBeNull();
  expect(navigation.push).not.toHaveBeenCalled();

  finish(Response.json({ chat: {
    id: "chat-created", workspace_id: workspace.id, owner_user_id: "alice", agent_id: agent.id,
    title: "New chat", visibility: "private", auto_mode: false, next_turn_seq: 1, archived_at: null,
    created_at: time, updated_at: time,
  } }, { status: 201 }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(paths.chat(workspace.slug, "chat-created")));
});

test("shared chat shows teammate names, AUTO pill toggles auto_mode, and stream tools collapse cleanly", async () => {
  let chatState = {
    id: "chat-shared", workspace_id: workspace.id, owner_user_id: "alice", agent_id: agent.id, title: "Team room",
    visibility: "workspace", auto_mode: false, next_turn_seq: 3, pending_draft_recovery: null, archived_at: null,
    created_at: time, updated_at: time,
  };
  const activeRun = {
    id: "run-1", workspace_id: workspace.id, scope: "chat", issue_id: null, chat_id: "chat-shared", squad_id: null,
    agent_id: agent.id, runtime_id: runtime.id, trigger_kind: "chat", triggered_by_type: "member", triggered_by_id: "alice",
    status: "running", attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "", steerable: true,
    run_mode: "rpc", claimed_at: time, started_at: time, finished_at: null, last_heartbeat_at: time,
    created_at: time, updated_at: time,
  };
  const events = [
    { seq: 1, kind: "tool_start", payload: { callId: "t1", name: "read_file", args: { path: "a.ts" } }, created_at: time },
    { seq: 2, kind: "tool_end", payload: { callId: "t1", isError: false, result: "ok" }, created_at: time },
    { seq: 3, kind: "tool_start", payload: { callId: "t2", name: "run_tests", args: {} }, created_at: time },
    { seq: 4, kind: "tool_end", payload: { callId: "t2", isError: false, result: "passed" }, created_at: time },
  ];

  const { requests } = mountChats(<ChatDetailPage id="chat-shared" />, (url, method, body) => {
    if (url.pathname === "/api/chats/chat-shared" && method === "GET") {
      return Response.json({
        chat: chatState,
        messages: [
          {
            id: "m1", chat_id: "chat-shared", turn_seq: 1, role: "user", author_type: "member", author_id: "alice",
            body: "My message", run_id: null, steered_run_id: null, status: "committed", created_at: time, updated_at: time,
          },
          {
            id: "m2", chat_id: "chat-shared", turn_seq: 2, role: "user", author_type: "member", author_id: "bob",
            body: "Teammate message", run_id: null, steered_run_id: null, status: "committed", created_at: time, updated_at: time,
          },
        ],
        active_run: activeRun,
        queued_runs: [],
        pending_draft_recovery: null,
      });
    }
    if (url.pathname === "/api/chats/chat-shared" && method === "PATCH") {
      const patch = body as { auto_mode?: boolean; visibility?: string };
      chatState = {
        ...chatState,
        ...(patch.auto_mode !== undefined ? { auto_mode: patch.auto_mode } : {}),
        ...(patch.visibility !== undefined ? { visibility: patch.visibility } : {}),
      };
      return Response.json({ chat: chatState });
    }
    if (url.pathname === "/api/chats/chat-shared/runs/run-1/events") {
      return Response.json({ events, has_more: false, next_after_seq: events.length });
    }
  });

  // Speaker names distinguish self vs teammate in shared chats.
  expect(await screen.findByText("Bob")).toBeTruthy();
  expect(screen.queryByText(t("chatSpeakerSelf", { name: "Alice" }))).toBeNull();

  expect((await screen.findByText(t("chatRunMetaTools", { count: 2 }))).closest("details")?.open).toBe(true);

  // Admin header exposes quick switch-runtime link.
  const switchLink = screen.getByRole("link", { name: new RegExp(agent.name) });
  expect(switchLink.getAttribute("href")).toBe(paths.agent(workspace.slug, agent.id));

  // AUTO toggle pill calls PATCH /api/chats/{id} with { auto_mode: true }.
  fireEvent.click(screen.getByRole("button", { name: t("chatComposerAdd") }));
  const autoButton = screen.getByRole("menuitemcheckbox", { name: t("chatAutoMenu") });
  expect(autoButton.getAttribute("aria-checked")).toBe("false");
  fireEvent.click(autoButton);
  await waitFor(() => expect(requests).toContainEqual({
    url: "/api/chats/chat-shared",
    method: "PATCH",
    body: { auto_mode: true },
  }));
  expect(await screen.findByRole("button", { name: new RegExp(t("chatAutoModeOn")) })).toBeTruthy();
});

test("non-steerable running chat distinguishes running queue hint from claimed starting hint", async () => {
  const chatState = {
    id: "chat-queue", workspace_id: workspace.id, owner_user_id: "alice", agent_id: agent.id, title: "Queue test",
    visibility: "private", auto_mode: false, next_turn_seq: 2, pending_draft_recovery: null, archived_at: null,
    created_at: time, updated_at: time,
  };
  const runningNonSteerable = {
    id: "run-q1", workspace_id: workspace.id, scope: "chat", issue_id: null, chat_id: "chat-queue", squad_id: null,
    agent_id: agent.id, runtime_id: runtime.id, trigger_kind: "chat", triggered_by_type: "member", triggered_by_id: "alice",
    status: "running", attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "", steerable: false,
    run_mode: "rpc", claimed_at: time, started_at: time, finished_at: null, last_heartbeat_at: time,
    created_at: time, updated_at: time,
  };
  mountChats(<ChatDetailPage id="chat-queue" />, (url, method) => {
    if (url.pathname === "/api/chats/chat-queue" && method === "GET") {
      return Response.json({
        chat: chatState, messages: [], active_run: runningNonSteerable, queued_runs: [], pending_draft_recovery: null,
      });
    }
    if (url.pathname === "/api/chats/chat-queue/runs/run-q1/events") {
      return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    }
  });
  expect(await screen.findByText(t("chatBusyRunningQueueHint"))).toBeTruthy();
});

test("NewChatDialog switches executor disclosure notice between private and workspace visibility", async () => {
  mountChats(<ChatsWorkbench><div /></ChatsWorkbench>, (url, method) => {
    if (url.pathname === "/api/chats" && method === "GET") {
      return Response.json({ chats: [], next_cursor: null });
    }
  });

  fireEvent.click(await screen.findByRole("button", { name: t("chatNew") }));
  fireEvent.click(screen.getByRole("button", { name: t("chatQuickPickerAdvanced") }));
  const dialog = await screen.findByRole("dialog", { name: t("chatCreateTitle") });
  expect(await within(dialog).findByText(t("chatPrivacyNotice", { machine: runtime.machine_name, owner: "Alice" }))).toBeTruthy();

  fireEvent.click(within(dialog).getByRole("radio", { name: new RegExp(t("chatVisibilityWorkspace"), "u") }));
  expect(await within(dialog).findByText(t("chatWorkspaceNotice", { machine: runtime.machine_name, owner: "Alice" }))).toBeTruthy();
});

test("QuickNewChatPopover filters agents and creates a private chat in one click", async () => {
  const secondAgent = { ...activeAgent, id: "agent-2", name: "QA Reviewer", description: "Checks PR quality", runtime_id: runtime.id };
  const createdChat = {
    id: "chat-quick-1", workspace_id: workspace.id, owner_user_id: "alice", agent_id: secondAgent.id, title: "",
    visibility: "private", auto_mode: false, next_turn_seq: 1, pending_draft_recovery: null, archived_at: null,
    created_at: time, updated_at: time,
  };
  const { requests, navigation } = mountChats(<ChatsWorkbench><ChatsPage /></ChatsWorkbench>, (url, method) => {
    if (url.pathname === "/api/chats" && method === "GET") return Response.json({ chats: [], next_cursor: null });
    if (url.pathname === "/api/agents" && method === "GET") return Response.json({ agents: [agent, secondAgent] });
    if (url.pathname === "/api/chats" && method === "POST") return Response.json({ chat: createdChat }, { status: 201 });
  });

  fireEvent.click(await screen.findByRole("button", { name: t("chatNew") }));
  const popover = await screen.findByRole("dialog", { name: t("chatQuickPickerLabel") });
  expect(within(popover).getByText(t("chatQuickPickerHeading"))).toBeTruthy();

  const search = within(popover).getByLabelText(t("chatQuickPickerSearchLabel"));
  expect(document.activeElement).toBe(search);
  fireEvent.change(search, { target: { value: "QA" } });

  expect(within(popover).queryByRole("button", { name: /Engineer/ })).toBeNull();
  fireEvent.click(within(popover).getByRole("button", { name: /QA Reviewer/ }));

  await waitFor(() => expect(requests).toContainEqual({
    url: "/api/chats",
    method: "POST",
    body: { agent_id: secondAgent.id },
  }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(paths.chat(workspace.slug, "chat-quick-1")));
});

test("non-owner member cannot see rename, archive, visibility, or delete buttons on shared chats, and only sees member-safe Chief starters", async () => {
  const chiefAgent = { ...activeAgent, id: "chief-1", name: "总管", runtime_id: runtime.id, is_chief_of_staff: true };
  const sharedChiefChat = {
    id: "chat-chief-shared",
    workspace_id: workspace.id,
    owner_user_id: "alice",
    agent_id: chiefAgent.id,
    title: "Team Chief Room",
    visibility: "workspace",
    auto_mode: false,
    next_turn_seq: 1,
    pending_draft_recovery: null,
    archived_at: null,
    created_at: time,
    updated_at: time,
  };
  const bobWorkspace = { ...workspace, role: "member" as const };
  const bobMe = {
    user: { id: "bob", email: "bob@example.test", name: "Bob", aboutMe: "", avatar: "", interfaceLanguage: null, timezone: null },
    workspaces: [bobWorkspace],
  };

  const fetch = vi.fn<typeof globalThis.fetch>(async (input) => {
    const url = new URL(String(input));
    if (url.pathname === "/api/chats/chat-chief-shared") {
      return Response.json({ chat: sharedChiefChat, messages: [], active_run: null, queued_runs: [], run_summaries: [] });
    }
    if (url.pathname === "/api/agents") return Response.json({ agents: [chiefAgent] });
    if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (url.pathname === "/api/members") return Response.json({ members });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });

  setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><ChatDetailPage id="chat-chief-shared" /></WorkspaceGuard></AuthGuard>,
    { api, cachedMe: bobMe, navigation: { pathname: paths.chat(workspace.slug, "chat-chief-shared") } },
  );

  expect(await screen.findByRole("heading", { name: "Team Chief Room" })).toBeTruthy();
  // Role B P0: non-owner member cannot manage chat lifecycle.
  fireEvent.click(screen.getByRole("button", { name: t("chatMoreActions") }));
  for (const key of ["chatRename", "chatArchive", "chatMakePrivate", "chatDelete"] as const) {
    expect(screen.queryByRole("menuitem", { name: t(key) })).toBeNull();
  }

  // All 3 Chief onboarding starter cards are offered to every member.
  const starters = await screen.findByRole("group", { name: t("chatChiefStartersLabel", { name: chiefAgent.name }) });
  expect(screen.getByText("我是总管，这个工作区的总控。你不用记住该找哪个智能体，把事情告诉我，我来理清楚、派给合适的人，并告诉你去哪看进展。可以从下面选一个开始，也可以直接说。")).toBeTruthy();
  expect(within(starters).getAllByRole("button")).toHaveLength(3);
  expect(within(starters).getByText(t("chatChiefStarterBoardTitle"))).toBeTruthy();
  expect(within(starters).getByText(t("chatChiefStarterTaskTitle"))).toBeTruthy();
  expect(within(starters).getByText(t("chatChiefStarterDigestTitle"))).toBeTruthy();
  fireEvent.click(within(starters).getByRole("button", { name: new RegExp(t("chatChiefStarterTaskTitle"), "u") }));
  expect(screen.getByLabelText(t("chatComposerLabel"))).toHaveProperty("value", t("chatChiefStarterTaskPrompt"));

  // Clear draft so starters reappear, then verify daily digest injects the detected browser IANA timezone.
  fireEvent.change(screen.getByLabelText(t("chatComposerLabel")), { target: { value: "" } });
  const startersAgain = await screen.findByRole("group", { name: t("chatChiefStartersLabel", { name: chiefAgent.name }) });
  const origDateTimeFormat = Intl.DateTimeFormat;
  vi.spyOn(Intl, "DateTimeFormat").mockImplementation((...args) => {
    const fmt = origDateTimeFormat(...args);
    return {
      ...fmt,
      resolvedOptions: () => ({ ...fmt.resolvedOptions(), timeZone: "America/Los_Angeles" }),
    } as Intl.DateTimeFormat;
  });
  try {
    fireEvent.click(within(startersAgain).getByRole("button", { name: new RegExp(t("chatChiefStarterDigestTitle"), "u") }));
    const digestValue = (screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement).value;
    expect(digestValue).toContain("America/Los_Angeles");
    expect(digestValue).not.toContain("北京时间");
    expect(digestValue).not.toContain("Beijing time");
  } finally {
    vi.restoreAllMocks();
  }
});

test("empty chat renders custom per-agent conversation_starters when configured", async () => {
  const customAgent = {
    ...activeAgent,
    id: "agent-custom",
    name: "架构顾问",
    runtime_id: runtime.id,
    conversation_starters: [
      { label: "审阅接口设计", prompt: "请帮我审阅这份 API 设计方案的边界条件。" },
      { label: "排查锁序风险", prompt: "请检查事务行锁顺序是否符合 lock-order.md。" },
    ],
  };
  const chat = {
    id: "chat-custom-1",
    workspace_id: workspace.id,
    owner_user_id: "alice",
    agent_id: customAgent.id,
    title: "Custom Starters Chat",
    visibility: "private",
    auto_mode: false,
    next_turn_seq: 0,
    pending_draft_recovery: null,
    archived_at: null,
    created_at: time,
    updated_at: time,
  };
  const fetch = vi.fn<typeof globalThis.fetch>(async (input) => {
    const url = new URL(String(input));
    if (url.pathname === "/api/chats/chat-custom-1") {
      return Response.json({ chat, messages: [], active_run: null, queued_runs: [], run_summaries: [] });
    }
    if (url.pathname === "/api/agents") return Response.json({ agents: [customAgent] });
    if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (url.pathname === "/api/members") return Response.json({ members });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}><ChatDetailPage id="chat-custom-1" /></WorkspaceGuard></AuthGuard>,
    { api, cachedMe: me, navigation: { pathname: paths.chat(workspace.slug, "chat-custom-1") } },
  );
  const starters = await screen.findByRole("group", { name: t("chatSuggestionsLabel") });
  expect(within(starters).getAllByRole("button")).toHaveLength(2);
  fireEvent.click(within(starters).getByRole("button", { name: "审阅接口设计" }));
  expect(screen.getByLabelText(t("chatComposerLabel"))).toHaveProperty("value", "请帮我审阅这份 API 设计方案的边界条件。");
});

test("daily digest starter prefers saved profile timezone over browser timezone", async () => {
  const chiefAgent = { ...activeAgent, id: "chief-tz", name: "总管", runtime_id: runtime.id, is_chief_of_staff: true };
  const chat = {
    id: "chat-chief-tz",
    workspace_id: workspace.id,
    owner_user_id: "alice",
    agent_id: chiefAgent.id,
    title: "Chief TZ Chat",
    visibility: "private",
    auto_mode: false,
    next_turn_seq: 0,
    pending_draft_recovery: null,
    archived_at: null,
    created_at: time,
    updated_at: time,
  };
  const fetch = vi.fn<typeof globalThis.fetch>(async (input) => {
    const url = new URL(String(input));
    if (url.pathname === "/api/chats/chat-chief-tz") {
      return Response.json({ chat, messages: [], active_run: null, queued_runs: [], run_summaries: [] });
    }
    if (url.pathname === "/api/agents") return Response.json({ agents: [chiefAgent] });
    if (url.pathname === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (url.pathname === "/api/members") return Response.json({ members });
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const meWithTimezone = {
    ...me,
    user: { ...me.user, timezone: "Europe/London" },
  };

  const origDateTimeFormat = Intl.DateTimeFormat;
  vi.spyOn(Intl, "DateTimeFormat").mockImplementation((...args) => {
    const fmt = origDateTimeFormat(...args);
    return {
      ...fmt,
      resolvedOptions: () => ({ ...fmt.resolvedOptions(), timeZone: "America/Los_Angeles" }),
    } as Intl.DateTimeFormat;
  });
  try {
    setup(
      <AuthGuard><WorkspaceGuard slug={workspace.slug}><ChatDetailPage id="chat-chief-tz" /></WorkspaceGuard></AuthGuard>,
      { api, cachedMe: meWithTimezone, navigation: { pathname: paths.chat(workspace.slug, "chat-chief-tz") } },
    );
    const starters = await screen.findByRole("group", { name: t("chatChiefStartersLabel", { name: chiefAgent.name }) });
    fireEvent.click(within(starters).getByRole("button", { name: new RegExp(t("chatChiefStarterDigestTitle"), "u") }));
    const digestValue = (screen.getByLabelText(t("chatComposerLabel")) as HTMLTextAreaElement).value;
    expect(digestValue).toContain("Europe/London");
    expect(digestValue).not.toContain("America/Los_Angeles");
  } finally {
    vi.restoreAllMocks();
  }
});
