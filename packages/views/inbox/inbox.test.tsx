import { createApiClient, paths, type Workspace } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { NavigationProvider, useNavigation } from "../platform/navigation";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AppShell } from "../layout/app-shell";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { me, setup, workspace } from "../test-support";
import { issue } from "../issues/issue-test-support";
import { InboxPage } from "./inbox-page";

const now = new Date().toISOString();

function wireItem(overrides: Partial<{
  id: string;
  issue_id: string | null;
  issue_identifier: string;
  issue_title: string;
  kind: string;
  title: string;
  body: string;
  actor_name: string;
  read_at: string | null;
  archived_at: string | null;
  snoozed_until: string | null;
  created_at: string;
  on_behalf_of_user_id: string;
  creation_agent_name: string;
  creation_requester_name: string;
  subscribed_by_agent: boolean;
  subscribed: boolean;
  actor_type: string;
  details: Record<string, string>;
}> = {}) {
  return {
    id: "inb-1",
    workspace_id: workspace.id,
    user_id: me.user.id,
    issue_id: "issue-42",
    issue_identifier: "BAT-42",
    issue_title: "Ship unified inbox",
    kind: "comment_mention",
    title: "Mentioned you on BAT-42",
    body: "Please check the new inbox layout",
    actor_type: "member",
    actor_id: "bob",
    actor_name: "Bob",
    read_at: null,
    archived_at: null,
    snoozed_until: null,
    returned_at: null,
    created_at: now,
    ...overrides,
  };
}

function InboxRoute() {
  const navigation = useNavigation();
  const [search, setSearch] = useState(navigation.search);
  return <NavigationProvider navigation={{ ...navigation, search, replace: href => {
    navigation.replace(href);
    setSearch(new URL(href, "https://baton.test").search);
  } }}>
    <InboxPage />
  </NavigationProvider>;
}

function mountInbox(tabs: {
  inbox?: ReturnType<typeof wireItem>[];
  snoozed?: ReturnType<typeof wireItem>[];
  archived?: ReturnType<typeof wireItem>[];
  unreadCount?: number;
  withAppShell?: boolean;
  search?: string;
  role?: Workspace["role"];
  respond?: (path: string, method: string, body: unknown) => Response | undefined;
  /** Moves items between tabs on archive, unarchive, snooze and unsnooze, keeping the original order. */
  stateful?: boolean;
} = {}) {
  const requests: { path: string; method: string; body: unknown }[] = [];
  const state = {
    inbox: tabs.inbox ?? [],
    snoozed: tabs.snoozed ?? [],
    archived: tabs.archived ?? [],
    unreadCount: tabs.unreadCount ?? (tabs.inbox ?? []).filter(item => !item.read_at).length,
  };
  const everything = [...state.inbox, ...state.snoozed, ...state.archived];
  const order = { inbox: everything, snoozed: everything, archived: everything };
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    requests.push({ path: url.pathname + url.search, method, body });
    const custom = tabs.respond?.(url.pathname, method, body);
    if (custom) return custom;
    if (url.pathname === "/api/reviews/mine") return Response.json({ reviews: [] });
    if (url.pathname === "/api/inbox/count") return Response.json({ unread_count: state.unreadCount });
    if (url.pathname === "/api/inbox" && method === "GET") {
      const tab = (url.searchParams.get("tab") ?? "inbox") as "inbox" | "snoozed" | "archived";
      return Response.json({ items: state[tab], unread_count: state.unreadCount });
    }
    if (method === "POST" && url.pathname.startsWith("/api/inbox/")) {
      const [, , , id, action] = url.pathname.split("/");
      const moves: Record<string, [keyof typeof order, keyof typeof order]> = {
        archive: ["inbox", "archived"], unarchive: ["archived", "inbox"], snooze: ["inbox", "snoozed"], unsnooze: ["snoozed", "inbox"],
      };
      const move = tabs.stateful && action ? moves[action] : undefined;
      const item = move && state[move[0]].find(row => row.id === id);
      if (move && item) {
        state[move[0]] = state[move[0]].filter(row => row !== item);
        state[move[1]] = [...state[move[1]], item].sort((a, b) => order[move[1]].indexOf(a) - order[move[1]].indexOf(b));
      }
      return new Response(null, { status: 204 });
    }
    return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return {
    requests,
    ...setup(
      <AuthGuard><WorkspaceGuard slug={workspace.slug}>
        {tabs.withAppShell ? <AppShell><InboxRoute /></AppShell> : <InboxRoute />}
      </WorkspaceGuard></AuthGuard>,
      {
        api,
        cachedMe: tabs.role ? { ...me, workspaces: [{ ...workspace, role: tabs.role }] } : me,
        navigation: { pathname: paths.inbox(workspace.slug), search: tabs.search ?? "" },
      },
    ),
  };
}

test.each(["timer", "focus", "visibility"])("an open inbox recovers expired snoozes on %s", async trigger => {
  vi.useFakeTimers();
  try {
    const start = Date.now();
    const first = start + 5_000, second = start + 15_000;
    const returned = wireItem({ issue_title: "Returned from snooze" });
    mountInbox({ withAppShell: true, respond: path => {
      const now = Date.now();
      const count = now < first ? 7 : now < second ? 8 : 9;
      if (path === "/api/inbox/count") return Response.json({
        unread_count: count, next_snooze_wake_at: now < second ? new Date(now < first ? first : second).toISOString() : null,
      });
      if (path === "/api/inbox") return Response.json({ items: now < first ? [] : [returned], unread_count: count });
    } });
    const badge = (count: number) => t("inboxUnreadBadge", { count });
    await vi.waitFor(() => expect(screen.getByText(badge(7), { selector: "h1 + span" })).toBeTruthy());
    expect(screen.queryByText(returned.issue_title)).toBeNull();
    if (trigger === "timer") {
      await act(() => vi.advanceTimersByTimeAsync(first - Date.now() + 1));
    } else {
      vi.setSystemTime(first + 1);
      if (trigger === "focus") fireEvent.focus(window);
      else fireEvent(document, new Event("visibilitychange"));
    }
    await vi.waitFor(() => expect(screen.getByText(badge(8), { selector: "h1 + span" })).toBeTruthy());
    expect(screen.getAllByText(returned.issue_title).length).toBeGreaterThan(0);
    expect(screen.getByTitle(t("issues") + " · " + badge(8))).toBeTruthy();
    await act(() => vi.advanceTimersByTimeAsync(second - Date.now() + 1));
    await vi.waitFor(() => expect(screen.getByText(badge(9), { selector: "h1 + span" })).toBeTruthy());
  } finally {
    vi.useRealTimers();
  }
});

test("row actions reveal on hover and keyboard focus and the context menu can archive", async () => {
  const { requests } = mountInbox({ inbox: [wireItem({ read_at: now })] });
  const row = await screen.findByRole("listitem");
  const unread = within(row).getByRole("button", { name: t("inboxMarkUnread") });
  const controls = unread.closest("[data-inbox-actions]");
  expect(controls?.className).toContain("opacity-0");
  expect(controls?.className).toContain("group-hover:opacity-100");
  expect(controls?.className).toContain("group-focus-within:opacity-100");
  unread.focus();
  expect(document.activeElement).toBe(unread);
  fireEvent.contextMenu(row, { clientX: 40, clientY: 60 });
  const menu = within(await screen.findByRole("menu"));
  expect(menu.getByRole("menuitem", { name: t("openInNewTab") })).toBeTruthy();
  expect(menu.getByRole("menuitem", { name: t("inboxMarkUnread") })).toBeTruthy();
  expect(menu.getByRole("menuitem", { name: t("inboxSnooze") })).toBeTruthy();
  expect(menu.queryByRole("menuitem", { name: /删除|delete/iu })).toBeNull();
  fireEvent.click(menu.getByRole("menuitem", { name: t("inboxArchive") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/inb-1/archive", method: "POST", body: undefined }));
});

test("inbox context menu opens via keyboard and supports snooze submenu", async () => {
  const { requests } = mountInbox({ inbox: [wireItem({ read_at: null })] });
  const row = await screen.findByRole("listitem");
  fireEvent.keyDown(row, { key: "ContextMenu" });
  const menu = within(await screen.findByRole("menu", { name: t("inboxContextMenu") }));
  expect(menu.getByRole("menuitem", { name: t("inboxMarkRead") })).toBeTruthy();
  fireEvent.click(menu.getByRole("menuitem", { name: t("inboxSnooze") }));
  const snoozeSub = within(await screen.findByRole("menu", { name: t("inboxSnooze") }));
  fireEvent.click(snoozeSub.getByRole("menuitem", { name: t("inboxSnooze3h") }));
  await waitFor(() => expect(requests.some(r => r.path === "/api/inbox/inb-1/snooze" && r.method === "POST")).toBe(true));
});

test("Inbox shortcuts operate on the open issue and leave focused editors alone", async () => {
  const { requests, navigation } = mountInbox({ inbox: [
    wireItem({ id: "first" }),
    wireItem({
      id: "next", issue_id: "id-43", issue_identifier: "ACM-43", read_at: now,
      on_behalf_of_user_id: "alice", creation_requester_name: "Alice",
      creation_agent_name: "Planner", subscribed_by_agent: true,
    }),
  ], respond: (path) => path === "/api/issues/id-43"
    ? Response.json({ ...issue(43, "todo", { title: "Next task" }), description: "Current issue context" }) : undefined });

  await screen.findByText("由 Planner 代表 Alice 创建");
  expect(screen.getByText("由智能体代你关注")).toBeTruthy();
  fireEvent.keyDown(window, { key: "j" });
  fireEvent.keyDown(window, { key: "ArrowDown" });
  const detail = within(await screen.findByRole("region", { name: t("inboxIssuePane") }));
  await detail.findByText("Current issue context");
  fireEvent.keyDown(window, { key: "h" });
  fireEvent.click(await screen.findByRole("menuitem", { name: t("inboxSnooze3h") }));
  await waitFor(() => expect(requests.some(request => request.path === "/api/inbox/next/snooze")).toBe(true));

  const editor = document.createElement("textarea");
  document.body.append(editor);
  try {
    editor.focus();
    fireEvent.keyDown(editor, { key: "u" });
    expect(requests.some(request => request.path === "/api/inbox/next/unread")).toBe(false);
  } finally {
    editor.remove();
  }
  fireEvent.keyDown(window, { key: "u" });
  await waitFor(() => expect(requests.some(request => request.path === "/api/inbox/next/unread")).toBe(true));
  fireEvent.keyDown(window, { key: "Enter" });
  expect(navigation.push).toHaveBeenCalledWith(paths.issue(workspace.slug, "ACM-43"));
  fireEvent.keyDown(window, { key: "e" });
  await waitFor(() => expect(requests.some(request => request.path === "/api/inbox/next/archive")).toBe(true));
});

test("renders inbox event kinds, unread pill, mark read/unread, mark all read, snooze, archive, and click-to-navigate", async () => {
  const items = [
    wireItem({ id: "i1", kind: "issue_assigned", issue_identifier: "BAT-1", issue_title: "Assign task", read_at: null }),
    wireItem({ id: "i2", kind: "comment_mention", issue_identifier: "BAT-2", issue_title: "Mention task", read_at: now }),
    wireItem({ id: "i3", kind: "review_requested", issue_identifier: "BAT-3", issue_title: "Review task", read_at: null }),
    wireItem({ id: "i4", kind: "run_completed", issue_identifier: "BAT-4", issue_title: "Run ok", read_at: now }),
    wireItem({ id: "i5", kind: "run_failed", issue_identifier: "BAT-5", issue_title: "Run fail", body: "run failed (verification checks failed)", read_at: now }),
    wireItem({ id: "i6", kind: "pr_linked", issue_identifier: "BAT-6", issue_title: "PR link", read_at: now }),
    wireItem({ id: "i7", kind: "pr_merged", issue_identifier: "BAT-7", issue_title: "PR merge", read_at: now }),
    wireItem({ id: "i8", kind: "autopilot_triggered", issue_identifier: "BAT-8", issue_title: "Auto run", read_at: now }),
    wireItem({ id: "i9", kind: "issue_blocked", issue_identifier: "BAT-9", issue_title: "Stopped task", body: "I need the **production** API key.", read_at: now }),
    wireItem({ id: "i10", kind: "squad_report", issue_identifier: "BAT-10", issue_title: "Squad task", body: "Approved and merged.", read_at: now }),
  ];

  const { requests, navigation } = mountInbox({ inbox: items, unreadCount: 2 });

  expect(await screen.findByRole("heading", { level: 1, name: t("inboxTitle") })).toBeTruthy();
  expect(await screen.findByText(t("inboxUnreadBadge", { count: 2 }))).toBeTruthy();

  for (const label of [
    t("inboxKindIssueAssigned"),
    t("inboxKindCommentMention"),
    t("inboxKindReviewRequested"),
    t("inboxKindRunCompleted"),
    t("inboxKindRunFailed"),
    t("runFailedVerificationChecks"),
    t("inboxKindPrLinked"),
    t("inboxKindPrMerged"),
    t("inboxKindAutopilotTriggered"),
    t("inboxKindIssueBlocked"),
    t("inboxKindSquadReport"),
  ]) {
    expect(screen.getByText(label)).toBeTruthy();
  }

  // An agent's request for a person shows its comment as plain text.
  expect(within(screen.getByText("Stopped task").closest("li")!).getByText("I need the production API key.")).toBeTruthy();

  // Clicking an unread issue link marks it read and navigates to the issue.
  const firstRow = screen.getByText("Assign task").closest("li")!;
  fireEvent.click(within(firstRow).getByRole("link"));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/i1/read", method: "POST", body: undefined }));
  expect(navigation.push).toHaveBeenCalledWith(paths.issue(workspace.slug, "BAT-1"));

  // Mark unread on an already read row.
  const secondRow = screen.getByText("Mention task").closest("li")!;
  fireEvent.click(within(secondRow).getByRole("button", { name: t("inboxMarkUnread") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/i2/unread", method: "POST", body: undefined }));

  // Snooze dropdown opens and posts snoozed_until.
  fireEvent.click(within(firstRow).getByRole("button", { name: t("inboxSnooze") }));
  const menu = screen.getByRole("menu", { name: t("inboxSnooze") });
  expect(within(menu).getByRole("menuitem", { name: t("inboxSnooze1h") })).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("inboxSnooze3h") })).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("inboxSnoozeTomorrow") })).toBeTruthy();
  expect(within(menu).getByRole("menuitem", { name: t("inboxSnoozeNextWeek") })).toBeTruthy();
  fireEvent.click(within(menu).getByRole("menuitem", { name: t("inboxSnooze1h") }));
  await waitFor(() => expect(requests.some(r => r.path === "/api/inbox/i1/snooze" && r.method === "POST")).toBe(true));

  // Archive item.
  fireEvent.click(within(firstRow).getByRole("button", { name: t("inboxArchive") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/i1/archive", method: "POST", body: undefined }));

  // Mark all read.
  fireEvent.click(screen.getByRole("button", { name: t("inboxMarkAllRead") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/read-all", method: "POST", body: undefined }));
});

test("an app connection notice links to the Apps page with a specific label", async () => {
  mountInbox({ inbox: [wireItem({ id: "a1", kind: "app_connection_required", issue_id: null, issue_identifier: "", issue_title: "",
    title: "Connect Calendar", details: { app_id: "calendar", run_id: "run-1" } })], unreadCount: 1 });
  const row = (await screen.findByText("Connect Calendar")).closest("li")!;
  expect(within(row).getByRole("link", { name: t("appOpenApps") }).getAttribute("href")).toBe(paths.apps(workspace.slug) + "?app=calendar");
});

test("supports snoozed and archived tabs with unsnooze/unarchive and renders empty states for all tabs", async () => {
  const { requests } = mountInbox({
    inbox: [],
    snoozed: [wireItem({ id: "s1", issue_identifier: "BAT-9", issue_title: "Snoozed item", snoozed_until: "2026-12-05T09:00:00Z" })],
    archived: [wireItem({ id: "a1", issue_identifier: "BAT-10", issue_title: "Archived item", archived_at: now })],
    unreadCount: 0,
  });

  expect(await screen.findByText(t("inboxEmptyInboxTitle"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("inboxMarkAllRead") })).toBeNull();

  const tabs = screen.getByRole("group", { name: t("inboxTabsLabel") });
  fireEvent.click(within(tabs).getByRole("button", { name: t("inboxTabSnoozed") }));
  expect(await screen.findByText("Snoozed item")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("inboxUnsnooze") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/s1/unsnooze", method: "POST", body: undefined }));

  fireEvent.click(within(tabs).getByRole("button", { name: t("inboxTabArchived") }));
  expect(await screen.findByText("Archived item")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("inboxUnarchive") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/a1/unarchive", method: "POST", body: undefined }));
});

test("shows empty states on empty snoozed and archived tabs", async () => {
  mountInbox({ inbox: [], snoozed: [], archived: [], unreadCount: 0 });
  expect(await screen.findByText(t("inboxEmptyInboxTitle"))).toBeTruthy();

  const tabs = screen.getByRole("group", { name: t("inboxTabsLabel") });
  fireEvent.click(within(tabs).getByRole("button", { name: t("inboxTabSnoozed") }));
  expect(await screen.findByText(t("inboxEmptySnoozedTitle"))).toBeTruthy();

  fireEvent.click(within(tabs).getByRole("button", { name: t("inboxTabArchived") }));
  expect(await screen.findByText(t("inboxEmptyArchivedTitle"))).toBeTruthy();
});

test("a guest's inbox has no review queue, even from a reviews link", async () => {
  const { requests } = mountInbox({ role: "guest", search: "?tab=reviews", inbox: [wireItem()] });
  const tabs = within(await screen.findByRole("group", { name: t("inboxTabsLabel") }));
  expect(tabs.queryByRole("button", { name: t("myReviews") })).toBeNull();
  expect(tabs.getByRole("button", { name: t("inboxTabInbox"), pressed: true })).toBeTruthy();
  expect(await screen.findByRole("listitem")).toBeTruthy();
  expect(requests.some(request => request.path.startsWith("/api/reviews/mine"))).toBe(false);
});

test("a reviews deep link shows the counted review queue and disables notification triage", async () => {
  const { requests, navigation } = mountInbox({
    search: "?source=menu&tab=reviews",
    inbox: [wireItem()],
    respond: path => path === "/api/reviews/mine" ? Response.json({ reviews: [
      { id: "pending", issue_id: "issue-42", identifier: "BAT-42", title: "Approve release", round_no: 1 },
    ] }) : undefined,
  });
  const tabs = within(await screen.findByRole("group", { name: t("inboxTabsLabel") }));
  const reviews = tabs.getByRole("button", { name: t("myReviews"), pressed: true });
  expect(await within(reviews).findByText("1")).toBeTruthy();
  expect((await screen.findByRole("link", { name: "Approve release" })).getAttribute("href"))
    .toBe(paths.issue(workspace.slug, "BAT-42"));
  expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  expect(screen.queryByText(t("inboxShortcuts"))).toBeNull();
  expect(screen.queryByRole("button", { name: t("inboxMarkAllRead") })).toBeNull();
  for (const key of ["j", "h", "u", "e", "Enter"]) fireEvent.keyDown(window, { key });
  expect(screen.queryByRole("region", { name: t("inboxPreview") })).toBeNull();
  expect(navigation.push).not.toHaveBeenCalled();
  expect(requests.some(r => r.method === "POST")).toBe(false);

  fireEvent.click(tabs.getByRole("button", { name: t("inboxTabInbox") }));
  expect(await screen.findByText("Ship unified inbox")).toBeTruthy();
  expect(navigation.replace).toHaveBeenLastCalledWith(paths.inbox(workspace.slug) + "?source=menu");
  fireEvent.click(reviews);
  expect(await screen.findByRole("link", { name: "Approve release" })).toBeTruthy();
  expect(navigation.replace).toHaveBeenLastCalledWith(paths.inbox(workspace.slug) + "?source=menu&tab=reviews");
});

test("chat task draft items show their outcome and system senders are localized", async () => {
  const draft = (id: string, status?: string, issue?: { id: string; identifier: string; title: string }) => wireItem({
    id, kind: "message_issue_draft", title: `Draft ${id}`, body: "", actor_type: "system",
    actor_name: "System", issue_id: issue?.id ?? null, issue_identifier: issue?.identifier ?? "", issue_title: issue?.title ?? "",
    read_at: status ? now : null, details: { draft_id: id, ...(status ? { draft_status: status } : {}) },
  });
  const { navigation } = mountInbox({ inbox: [
    draft("pending"),
    draft("created", "created", { id: "issue-9", identifier: "BAT-9", title: "Renamed task" }),
    draft("discarded", "discarded"),
    draft("expired", "expired"),
  ] });
  expect(await screen.findByText(t("messageDraftInbox"))).toBeTruthy();
  expect(screen.getByText(t("messageDraftInboxCreated"))).toBeTruthy();
  expect(screen.getByText(t("messageDraftInboxDiscarded"))).toBeTruthy();
  expect(screen.getByText(t("messageDraftInboxExpired"))).toBeTruthy();
  expect(screen.getAllByText(t("inboxActorSystem"))).toHaveLength(4);
  expect(screen.queryByText("System")).toBeNull();
  const created = screen.getByText("Renamed task").closest("li")!;
  fireEvent.click(within(created).getByRole("link"));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(paths.issue(workspace.slug, "BAT-9")));
});

test("snoozing until a picked time posts that time", async () => {
  const { requests } = mountInbox({ inbox: [wireItem({ id: "pick" })] });
  const row = (await screen.findByText("Ship unified inbox")).closest("li")!;
  fireEvent.click(within(row).getByRole("button", { name: t("inboxSnooze") }));
  fireEvent.click(within(screen.getByRole("menu", { name: t("inboxSnooze") })).getByRole("menuitem", { name: t("inboxSnoozeCustom") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("inboxSnooze") }));
  const input = dialog.getByLabelText(t("inboxSnoozeTimeLabel"));
  fireEvent.change(input, { target: { value: "2000-01-01T09:00" } });
  fireEvent.click(dialog.getByRole("button", { name: t("inboxSnoozeConfirm") }));
  expect(await dialog.findByText(t("inboxSnoozeTimePast"))).toBeTruthy();
  expect(requests.some(request => request.path === "/api/inbox/pick/snooze")).toBe(false);

  const picked = new Date(Date.now() + 2 * 24 * 60 * 60 * 1000);
  picked.setHours(14, 45, 0, 0);
  const pad = (n: number) => String(n).padStart(2, "0");
  fireEvent.change(input, { target: { value: `${picked.getFullYear()}-${pad(picked.getMonth() + 1)}-${pad(picked.getDate())}T14:45` } });
  fireEvent.click(dialog.getByRole("button", { name: t("inboxSnoozeConfirm") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/pick/snooze", method: "POST", body: { until: picked.toISOString() } }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

test("archive all confirms the count of the current tab and archives exactly those items", async () => {
  const { requests } = mountInbox({
    inbox: [wireItem({ id: "a", read_at: now }), wireItem({ id: "b", read_at: now, issue_title: "Second" })],
    snoozed: [wireItem({ id: "s", snoozed_until: "2026-12-05T09:00:00Z" })],
    respond: (path, method) => path === "/api/inbox/archive-all" && method === "POST" ? Response.json({ archived: 2 }) : undefined,
  });
  await screen.findByText("Second");
  fireEvent.click(screen.getByRole("button", { name: t("inboxArchiveAll") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("inboxArchiveAllTitle", { count: 2 }) }));
  fireEvent.click(dialog.getByRole("button", { name: t("cancel") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(requests.some(request => request.path === "/api/inbox/archive-all")).toBe(false);

  fireEvent.click(screen.getByRole("button", { name: t("inboxArchiveAll") }));
  const confirm = within(await screen.findByRole("dialog", { name: t("inboxArchiveAllTitle", { count: 2 }) }));
  fireEvent.click(confirm.getByRole("button", { name: t("inboxArchive") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/archive-all", method: "POST", body: { tab: "inbox", ids: ["a", "b"] } }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  const tabs = screen.getByRole("group", { name: t("inboxTabsLabel") });
  fireEvent.click(within(tabs).getByRole("button", { name: t("inboxTabArchived") }));
  await screen.findByText(t("inboxEmptyArchivedTitle"));
  expect(screen.queryByRole("button", { name: t("inboxArchiveAll") })).toBeNull();
  fireEvent.click(within(tabs).getByRole("button", { name: t("inboxTabSnoozed") }));
  fireEvent.click(await screen.findByRole("button", { name: t("inboxArchiveAll") }));
  const snoozedConfirm = within(await screen.findByRole("dialog", { name: t("inboxArchiveAllTitle", { count: 1 }) }));
  fireEvent.click(snoozedConfirm.getByRole("button", { name: t("inboxArchive") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/archive-all", method: "POST", body: { tab: "snoozed", ids: ["s"] } }));
});

function notes(...titles: string[]) {
  return titles.map(title => wireItem({ id: title.toLowerCase(), issue_id: null, issue_identifier: "", issue_title: "", title, read_at: now }));
}

function selectedTitle() {
  return [...document.querySelectorAll('[data-inbox-select][aria-pressed="true"]')].map(button => button.textContent);
}

test("archiving the open item opens the next one and Z undoes the archive", async () => {
  const { requests } = mountInbox({ inbox: notes("First", "Second", "Third"), stateful: true });
  fireEvent.click(await screen.findByRole("button", { name: "First" }));
  await screen.findByRole("region", { name: t("inboxPreview") });
  fireEvent.keyDown(window, { key: "e" });
  await waitFor(() => expect(screen.queryByRole("button", { name: "First" })).toBeNull());
  expect(selectedTitle()).toEqual(["Second"]);
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Second" }));
  const notice = await screen.findByRole("status", { name: t("inboxUndoNoticeLabel") });
  expect(within(notice).getByText(t("inboxArchivedNotice", { title: "First" }))).toBeTruthy();

  fireEvent.keyDown(window, { key: "z" });
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/first/unarchive", method: "POST", body: undefined }));
  await screen.findByRole("button", { name: "First" });
  await waitFor(() => expect(selectedTitle()).toEqual(["First"]));
  expect(screen.queryByRole("status", { name: t("inboxUndoNoticeLabel") })).toBeNull();
});

test("snoozing the last open item selects the previous one and the notice undoes the snooze", async () => {
  const { requests } = mountInbox({ inbox: notes("First", "Second"), stateful: true });
  fireEvent.click(await screen.findByRole("button", { name: "Second" }));
  const preview = within(await screen.findByRole("region", { name: t("inboxPreview") }));
  fireEvent.click(preview.getByRole("button", { name: t("inboxSnooze") }));
  fireEvent.click(within(screen.getByRole("menu", { name: t("inboxSnooze") })).getByRole("menuitem", { name: t("inboxSnooze3h") }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Second" })).toBeNull());
  expect(selectedTitle()).toEqual(["First"]);
  const notice = within(await screen.findByRole("status", { name: t("inboxUndoNoticeLabel") }));
  fireEvent.click(notice.getByRole("button", { name: t("inboxUndo") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/second/unsnooze", method: "POST", body: undefined }));
  await screen.findByRole("button", { name: "Second" });
});

test("unsubscribe and archive leaves a followed issue and its undo follows it again", async () => {
  const { requests } = mountInbox({
    inbox: [wireItem({ id: "followed", subscribed: true, read_at: now }), wireItem({ id: "other", issue_id: "issue-7", issue_title: "Not followed", read_at: now })],
    stateful: true,
    respond: (path, method, body) => path.endsWith("/subscribe") && method === "POST"
      ? Response.json({ subscribed: (body as { subscribed: boolean }).subscribed, subscriber_ids: [] }) : undefined,
  });
  fireEvent.contextMenu((await screen.findByText("Not followed")).closest("li")!);
  expect(within(await screen.findByRole("menu")).queryByRole("menuitem", { name: t("inboxUnsubscribeArchive") })).toBeNull();
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

  fireEvent.contextMenu(screen.getByText("Ship unified inbox").closest("li")!);
  fireEvent.click(within(await screen.findByRole("menu")).getByRole("menuitem", { name: t("inboxUnsubscribeArchive") }));
  await waitFor(() => expect(requests.filter(request => request.method === "POST").map(request => [request.path, request.body])).toEqual([
    ["/api/issues/issue-42/subscribe", { subscribed: false }],
    ["/api/inbox/followed/archive", undefined],
  ]));
  const notice = within(await screen.findByRole("status", { name: t("inboxUndoNoticeLabel") }));
  expect(notice.getByText(t("inboxUnsubscribedNotice", { title: "Ship unified inbox" }))).toBeTruthy();
  fireEvent.click(notice.getByRole("button", { name: t("inboxUndo") }));
  await waitFor(() => expect(requests.filter(request => request.method === "POST").slice(2).map(request => [request.path, request.body])).toEqual([
    ["/api/issues/issue-42/subscribe", { subscribed: true }],
    ["/api/inbox/followed/unarchive", undefined],
  ]));
});

test("an emptied inbox says it is caught up and still undoes the last archive", async () => {
  const { requests } = mountInbox({ inbox: notes("Only"), stateful: true });
  const row = (await screen.findByRole("button", { name: "Only" })).closest("li")!;
  fireEvent.click(within(row).getByRole("button", { name: t("inboxArchive") }));
  const empty = (await screen.findByText(t("inboxEmptyInboxTitle"))).parentElement!.parentElement!;
  expect(within(empty).getByText(t("inboxArchivedNotice", { title: "Only" }))).toBeTruthy();
  expect(screen.getAllByRole("button", { name: t("inboxUndo") })).toHaveLength(1);
  fireEvent.click(within(empty).getByRole("button", { name: t("inboxUndo") }));
  await waitFor(() => expect(requests).toContainEqual({ path: "/api/inbox/only/unarchive", method: "POST", body: undefined }));
  await screen.findByRole("button", { name: "Only" });
});

test("Z undoes the recent row actions one after another and opens each restored row", async () => {
  const { requests } = mountInbox({ inbox: notes("First", "Second", "Third", "Fourth"), stateful: true });
  fireEvent.click(await screen.findByRole("button", { name: "First" }));
  fireEvent.keyDown(window, { key: "e" });
  await waitFor(() => expect(selectedTitle()).toEqual(["Second"]));
  fireEvent.keyDown(window, { key: "e" });
  await waitFor(() => expect(selectedTitle()).toEqual(["Third"]));
  fireEvent.keyDown(window, { key: "h" });
  fireEvent.click(await screen.findByRole("menuitem", { name: t("inboxSnooze3h") }));
  await waitFor(() => expect(selectedTitle()).toEqual(["Fourth"]));
  const notice = () => screen.getByRole("status", { name: t("inboxUndoNoticeLabel") });
  await waitFor(() => expect(notice().textContent).toContain("Third"));

  for (const [title, path, next] of [
    ["Third", "/api/inbox/third/unsnooze", t("inboxArchivedNotice", { title: "Second" })],
    ["Second", "/api/inbox/second/unarchive", t("inboxArchivedNotice", { title: "First" })],
    ["First", "/api/inbox/first/unarchive", undefined],
  ] as const) {
    fireEvent.keyDown(document.activeElement ?? window, { key: "z" });
    await waitFor(() => expect(requests.some(request => request.path === path)).toBe(true));
    await waitFor(() => expect(selectedTitle()).toEqual([title]));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: title })));
    if (next) await waitFor(() => expect(within(notice()).getByText(next)).toBeTruthy());
    else await waitFor(() => expect(screen.queryByRole("status", { name: t("inboxUndoNoticeLabel") })).toBeNull());
  }
});

test("archive all is not undoable and drops earlier undo steps", async () => {
  const { requests } = mountInbox({
    inbox: notes("First", "Second"), stateful: true,
    respond: (path, method) => path === "/api/inbox/archive-all" && method === "POST" ? Response.json({ archived: 1 }) : undefined,
  });
  fireEvent.click(await screen.findByRole("button", { name: "First" }));
  fireEvent.keyDown(window, { key: "e" });
  await screen.findByRole("status", { name: t("inboxUndoNoticeLabel") });
  fireEvent.click(screen.getByRole("button", { name: t("inboxArchiveAll") }));
  fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: t("inboxArchive") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(screen.queryByRole("status", { name: t("inboxUndoNoticeLabel") })).toBeNull());
  fireEvent.keyDown(window, { key: "z" });
  await new Promise(resolve => setTimeout(resolve, 50));
  expect(requests.some(request => request.path.endsWith("/unarchive"))).toBe(false);
});

test("confirming a picked snooze time returns focus to the list", async () => {
  mountInbox({ inbox: notes("First", "Second"), stateful: true });
  fireEvent.click(await screen.findByRole("button", { name: "First" }));
  const preview = within(await screen.findByRole("region", { name: t("inboxPreview") }));
  fireEvent.click(preview.getByRole("button", { name: t("inboxSnooze") }));
  fireEvent.click(within(screen.getByRole("menu", { name: t("inboxSnooze") })).getByRole("menuitem", { name: t("inboxSnoozeCustom") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("inboxSnooze") }));
  fireEvent.click(dialog.getByRole("button", { name: t("inboxSnoozeConfirm") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "Second" })));
});

test("a repeated check failure shows the client failure text and the check result on a separate line", async () => {
  mountInbox({ inbox: [wireItem({ id: "repeat", kind: "run_failed", issue_identifier: "BAT-5", issue_title: "Gate task",
    body: "run failed (the same verification failure happened twice)\nCheck gate-check. Expected: pass (exit code 0). Actual: exit code 2.\nboom", read_at: now })] });
  const row = within((await screen.findByText("Gate task")).closest("li")!);
  expect(row.getByText(t("runFailedVerificationRepeated"))).toBeTruthy();
  expect(row.getByText("Check gate-check. Expected: pass (exit code 0). Actual: exit code 2.")).toBeTruthy();
  expect(row.queryByText(/boom/)).toBeNull();
});

test("a notification without an issue opens the preview card", async () => {
  mountInbox({ inbox: [wireItem({ id: "doc", kind: "app_connection_required", issue_id: null, issue_identifier: "", issue_title: "",
    title: "Connect Calendar", body: "The calendar app needs you to sign in again", details: { app_id: "calendar" } })] });
  fireEvent.click(await screen.findByRole("button", { name: "Connect Calendar" }));
  const preview = within(await screen.findByRole("region", { name: t("inboxPreview") }));
  expect(preview.getByRole("heading", { name: "Connect Calendar" })).toBeTruthy();
  expect(preview.getByText("The calendar app needs you to sign in again")).toBeTruthy();
  expect(preview.getByRole("link", { name: t("appOpenApps") }).getAttribute("href")).toBe(paths.apps(workspace.slug) + "?app=calendar");
  expect(screen.queryByRole("region", { name: t("inboxIssuePane") })).toBeNull();
});

test("a row summary shows a mentioned member by their current name", async () => {
  const member = "6f1c2b9e-1d2a-4c3b-8e4f-5a6b7c8d9e0f";
  mountInbox({
    inbox: [wireItem({ body: `[@成员](mention://member/${member}) 看看` })],
    respond: path => path === "/api/members" ? Response.json({ members: [{
      user_id: member, name: "Alice Chen", email: "alice@example.test", role: "member",
    }] }) : undefined,
  });
  expect(await screen.findByText("@Alice Chen 看看")).toBeTruthy();
});
