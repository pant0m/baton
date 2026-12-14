import { wakeupEditorCopy } from "../i18n/catalog/issue-wakeup-editor";
import { createApiClient, createMemoryStorage } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { ChatDetailPage } from "../chats/chat-detail-page";
import { formatCalendarDate, t } from "../i18n";
import { KeyboardShortcutsDialog } from "../layout/keyboard-shortcuts-dialog";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, click, fill, me, setup, workspace } from "../test-support";
import { CommentThread } from "./comment-thread";
import { getTodayIsoDate } from "./gantt-view";
import { IssuePage } from "./issue-page";
import { IssuesPage } from "./issues-page";
import { failure, issue, labelSummary, mountIssues, switchLayout, toggleFilter } from "./issue-test-support";

const date = "2026-12-01T10:00:00Z";
const future = "2026-12-01T14:00:00Z";

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

test("validates start/due date order in CreateIssueDialog, renders GanttView with dependencies and scale toggle, schedules unscheduled issues today, and saves gantt views", async () => {
  const rows: ReturnType<typeof issue>[] = [
    issue(1, "todo", { title: "Foundation spec", start_date: "2026-12-01", due_date: "2026-12-03" }),
    issue(2, "review", { title: "Review milestone", waiting_count: 1, start_date: "2026-12-04", due_date: "2026-12-06" }),
    issue(3, "todo", { title: "Backlog item without dates" }),
  ];
  const savedViews: Record<string, unknown>[] = [];

  const { writes } = mountIssues(<IssuesPage />, {
    issues: rows,
    respond: (url, method, body) => {
      if (url.pathname === "/api/issues/id-2/dependencies") {
        return Response.json({
          waiting_on: [{ id: "id-1", identifier: "ACM-1", title: "Foundation spec", status_key: "todo", state: "waiting" }],
          blocking: [],
        });
      }
      if (url.pathname === "/api/issues/id-3" && method === "PATCH") {
        const patch = body as { start_date?: string | null; due_date?: string | null };
        rows[2] = {
          ...rows[2]!,
          start_date: patch.start_date ?? null,
          due_date: patch.due_date ?? null,
        };
        return Response.json(rows[2]);
      }
      if (url.pathname === "/api/issue-views" && method === "GET") {
        return Response.json({ views: savedViews });
      }
      if (url.pathname === "/api/issue-views" && method === "POST") {
        const payload = body as { name: string; layout: string; filters: Record<string, unknown> };
        const created = {
          id: "view-gantt-1",
          name: payload.name,
          project_id: null,
          layout: payload.layout,
          filters: payload.filters,
          unavailable_filters: [],
          shared: false,
          owner: { id: "alice", name: "Alice" },
          mine: true,
          created_at: date,
          updated_at: date,
        };
        savedViews.push(created);
        return Response.json(created, { status: 201 });
      }
    },
  });

  await screen.findByRole("link", { name: "Foundation spec" });

  // Validate dueDate >= startDate in CreateIssueDialog.
  click(t("issueNew"));
  const createDialog = await screen.findByRole("dialog", { name: t("issueNew") });
  fill(t("issueTitle"), "Invalid dates task");
  fireEvent.click(within(createDialog).getByRole("button", { name: t("issueCreateMoreFields") }));
  fireEvent.change(within(createDialog).getByLabelText(t("issueStartDate")), { target: { value: "2026-12-10" } });
  fireEvent.change(within(createDialog).getByLabelText(t("issueDueDate")), { target: { value: "2026-12-05" } });
  within(createDialog).getByRole("button", { name: t("issueCreate") }).click();
  expect(await within(createDialog).findByText(t("issueDateOrder"))).toBeTruthy();
  within(createDialog).getByRole("button", { name: t("cancel") }).click();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  // Switch to Gantt layout.
  await switchLayout("issueGanttView");
  const ganttRegion = await screen.findByRole("region", { name: t("ganttViewLabel") });
  const bar1 = ganttRegion.querySelector('[data-gantt-bar="ACM-1"]')!;
  expect(bar1).toBeTruthy();
  expect(ganttRegion.querySelector('[data-gantt-bar="ACM-2"]')).toBeTruthy();
  await waitFor(() => {
    expect(ganttRegion.querySelector('[data-gantt-edge="id-1->id-2"]')).toBeTruthy();
  });

  // Right-clicking a Gantt timeline bar opens the issue context menu.
  fireEvent.contextMenu(bar1, { clientX: 200, clientY: 180 });
  const ganttMenu = await screen.findByRole("menu", { name: t("issueContextMenu", { name: "ACM-1" }) });
  expect(within(ganttMenu).getByRole("menuitem", { name: t("issueActionRename") })).toBeTruthy();
  fireEvent.keyDown(ganttMenu, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("menu", { name: t("issueContextMenu", { name: "ACM-1" }) })).toBeNull());

  // Toggle scale to Week and back to Day.
  fireEvent.click(within(ganttRegion).getByRole("button", { name: t("ganttScaleWeek") }));
  fireEvent.click(within(ganttRegion).getByRole("button", { name: t("ganttScaleDay") }));

  // Schedule unscheduled issue today with 1 click.
  const today = getTodayIsoDate();
  fireEvent.click(within(ganttRegion).getByRole("button", { name: t("ganttScheduleToday") }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/id-3",
      method: "PATCH",
      body: { start_date: today, due_date: today },
    }),
  );

  // Save view with gantt layout.
  click(t("viewMenu"));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("viewSave") }));
  const saveDialog = await screen.findByRole("dialog", { name: t("viewSaveTitle") });
  fill(t("viewName"), "Sprint Gantt");
  within(saveDialog).getByRole("button", { name: t("save") }).click();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toMatchObject({
    path: "/api/issue-views",
    method: "POST",
    body: { name: "Sprint Gantt", layout: "gantt" },
  });
});

test("supports List multi-select checkboxes, Shift-click range selection, BatchActionToolbar with skipped gate summary, batch delete confirm, and auto-clear on filter change", async () => {
  const storage = createMemoryStorage();
  const rows = [
    issue(1, "todo", { title: "Row one" }),
    issue(2, "todo", { title: "Row two" }),
    issue(3, "todo", { title: "Row three" }),
  ];

  const { writes } = mountIssues(<IssuesPage />, {
    storage,
    issues: rows,
    respond: (url, method, body) => {
      if (url.pathname === "/api/issues/batch" && method === "POST") {
        const payload = body as { action: string; issue_ids: string[] };
        if (payload.action === "delete") {
          return Response.json({
            updated_ids: [],
            deleted_ids: payload.issue_ids,
            skipped: [],
          });
        }
        return Response.json({
          updated_ids: ["id-1", "id-2"],
          deleted_ids: [],
          skipped: [{ id: "id-3", identifier: "ACM-3", reason: "human review required", code: "review_required", field: "" }],
        });
      }
    },
  });

  await screen.findByRole("link", { name: "Row one" });
  await switchLayout("issueListView");

  const cb1 = await screen.findByRole("checkbox", { name: t("batchSelectIssue", { identifier: "ACM-1" }) });
  const cb2 = screen.getByRole("checkbox", { name: t("batchSelectIssue", { identifier: "ACM-2" }) });
  const cb3 = screen.getByRole("checkbox", { name: t("batchSelectIssue", { identifier: "ACM-3" }) });

  // Click ACM-1 then Shift-click ACM-3 -> selects ACM-1, ACM-2, ACM-3!
  fireEvent.click(cb1);
  fireEvent.click(cb3, { shiftKey: true });
  expect((cb1 as HTMLInputElement).checked).toBe(true);
  expect((cb2 as HTMLInputElement).checked).toBe(true);
  expect((cb3 as HTMLInputElement).checked).toBe(true);

  const toolbar = await screen.findByRole("toolbar", { name: t("batchToolbarLabel") });
  expect(within(toolbar).getByText(t("batchSelectedCount", { count: 3 }))).toBeTruthy();

  // Trigger batch status change -> returns skipped ACM-3 warning banner and keeps only ACM-3 selected.
  fireEvent.change(within(toolbar).getByLabelText(t("batchActionStatus")), { target: { value: "done" } });
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/batch",
      method: "POST",
      body: { issue_ids: ["id-1", "id-2", "id-3"], action: "update", status_key: "done" },
    }),
  );
  const skippedAlert = await screen.findByRole("alert");
  expect(skippedAlert.textContent).toContain(t("batchSkipItem", { identifier: "ACM-3", reason: t("batchSkipReview") }));
  expect((cb3 as HTMLInputElement).checked).toBe(true);
  expect((cb1 as HTMLInputElement).checked).toBe(false);

  // Changing filter automatically clears selection.
  await toggleFilter("createdAt", t("dateWindow7d"));
  await waitFor(() => expect(screen.queryByRole("toolbar", { name: t("batchToolbarLabel") })).toBeNull());

  // Select All + Batch Delete with ConfirmDialog.
  await toggleFilter("createdAt", t("dateWindow7d"));
  const selectAll = await screen.findByRole("checkbox", { name: t("batchSelectAll") });
  fireEvent.click(selectAll);
  const deleteToolbar = await screen.findByRole("toolbar", { name: t("batchToolbarLabel") });
  fireEvent.click(within(deleteToolbar).getByRole("button", { name: t("batchActionDelete") }));
  const confirmDialog = await screen.findByRole("dialog", { name: t("batchDeleteConfirmTitle") });
  within(confirmDialog).getByRole("button", { name: t("batchActionDelete") }).click();
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/batch",
      method: "POST",
      body: { issue_ids: ["id-1", "id-2", "id-3"], action: "delete" },
    }),
  );
});

test("opens IssuePeekDrawer via Space shortcut, auto-marks unread issues read, edits fields inline, documents Space shortcut, and previews parent via IssueHoverCard", async () => {
  const rows = [
    {
      ...issue(1, "todo", {
        title: "Parent epic",
        priority: "high",
        owner_id: "alice",
        assignee: { type: "member", id: "alice" },
      }),
      due_date: "2026-12-15",
      unread: true,
    },
    {
      ...issue(2, "todo", { title: "Child task", parent_id: "id-1", labels: [labelSummary("ui")] }),
      unread: false,
    },
  ];

  const { writes } = mountIssues(<IssuesPage />, {
    issues: rows,
    respond: (url, method, body) => {
      if (url.pathname === "/api/issues/id-1/read" && method === "POST") {
        rows[0] = { ...rows[0]!, unread: false };
        return Response.json({ issue_id: "id-1", last_read_at: date });
      }
      if (url.pathname === "/api/issues/id-1" && method === "PATCH") {
        const patch = body as Record<string, unknown>;
        Object.assign(rows[0]!, patch);
        return Response.json(rows[0]);
      }
    },
  });

  await screen.findByRole("link", { name: "Parent epic" });
  expect(document.querySelector('[data-unread-dot="ACM-1"]')).toBeTruthy();

  // Focus ACM-1 with J, then open IssuePeekDrawer with Space!
  fireEvent.keyDown(window, { key: "j" });
  fireEvent.keyDown(window, { key: " ", code: "Space" });

  const drawer = await screen.findByRole("complementary", { name: t("issuePeekDrawerLabel") });
  expect(await within(drawer).findByText("Parent epic")).toBeTruthy();
  expect(within(drawer).getByRole("link", { name: t("issuePeekOpenFull") })).toBeTruthy();

  // Opening IssuePeekDrawer automatically marks unread issue as read.
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/id-1/read",
      method: "POST",
      body: undefined,
    }),
  );

  // Quick-edit priority inside IssuePeekDrawer.
  fireEvent.click(within(drawer).getByRole("button", { name: t("issuePriority") }));
  const priorityMenu = await screen.findByRole("menu", { name: t("issuePriority") });
  fireEvent.click(within(priorityMenu).getByRole("menuitemradio", { name: t("projectPriorityUrgent") }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/id-1",
      method: "PATCH",
      body: { priority: "urgent" },
    }),
  );

  // Pressing Space while search input is focused does NOT close or toggle Peek!
  const searchInput = screen.getByPlaceholderText(t("issueSearch"));
  searchInput.focus();
  fireEvent.keyDown(searchInput, { key: " ", code: "Space" });
  expect(screen.getByRole("complementary", { name: t("issuePeekDrawerLabel") })).toBeTruthy();
  searchInput.blur();

  // Close drawer with Escape.
  fireEvent.keyDown(drawer, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("complementary", { name: t("issuePeekDrawerLabel") })).toBeNull());

  // Hover parent pill on Child task -> IssueHoverCard shows debounced preview!
  vi.useFakeTimers();
  const parentPill = document.querySelector('[data-parent-lineage="ACM-1"]')!;
  fireEvent.mouseEnter(parentPill.parentElement!);
  await act(async () => {
    vi.advanceTimersByTime(250);
  });
  vi.useRealTimers();

  const hoverCard = await screen.findByRole("tooltip", { name: t("issueHoverPreviewLabel", { identifier: "ACM-1" }) });
  expect(within(hoverCard).getByText("Parent epic")).toBeTruthy();
  expect(within(hoverCard).getByText(formatCalendarDate("2026-12-15"))).toBeTruthy();
  expect(within(hoverCard).getAllByText("Alice")).toHaveLength(2);

  // KeyboardShortcutsDialog documents Space peek shortcut.
  setup(<KeyboardShortcutsDialog onClose={() => undefined} />);
  expect(screen.getByText(t("shortcutIssuePeek"))).toBeTruthy();
});

test("IssuePeekDrawer keeps keyboard triage in sync after stepping, toggles date inputs cleanly, and does not slam shut on Escape while typing a comment", async () => {
  const rows = [
    {
      ...issue(1, "todo", { title: "First issue", priority: "low" }),
      due_date: "2026-12-15",
    },
    {
      ...issue(2, "todo", { title: "Second issue", priority: "medium" }),
    },
  ];

  const { writes } = mountIssues(<IssuesPage />, {
    issues: rows,
    respond: (url, method, body) => {
      if (url.pathname === "/api/issues/id-2" && method === "PATCH") {
        const patch = body as Record<string, unknown>;
        Object.assign(rows[1]!, patch);
        return Response.json(rows[1]);
      }
    },
  });

  await screen.findByRole("link", { name: "First issue" });

  // Focus ACM-1 with J and open Peek with Space.
  fireEvent.keyDown(window, { key: "j" });
  fireEvent.keyDown(window, { key: " ", code: "Space" });

  const drawer = await screen.findByRole("complementary", { name: t("issuePeekDrawerLabel") });
  expect(await within(drawer).findByText("First issue")).toBeTruthy();

  // Even when due_date is set, the date editor starts collapsed and toggles open/closed on click.
  const dateToggle = within(drawer).getByRole("button", { name: new RegExp(formatCalendarDate("2026-12-15")) });
  expect(dateToggle.getAttribute("aria-expanded")).toBe("false");
  expect(within(drawer).queryByLabelText(t("issueDueDate"))).toBeNull();
  fireEvent.click(dateToggle);
  expect(dateToggle.getAttribute("aria-expanded")).toBe("true");
  expect(within(drawer).getByLabelText(t("issueDueDate"))).toBeTruthy();
  fireEvent.click(dateToggle);
  expect(within(drawer).queryByLabelText(t("issueDueDate"))).toBeNull();

  // Pressing Escape inside the comment composer blurs the composer instead of slamming the drawer shut.
  const commentBox = await within(drawer).findByRole("textbox");
  commentBox.focus();
  fireEvent.change(commentBox, { target: { value: "Work in progress note" } });
  fireEvent.keyDown(commentBox, { key: "Escape" });
  expect(screen.getByRole("complementary", { name: t("issuePeekDrawerLabel") })).toBeTruthy();

  // Step to ACM-2 inside the drawer using J, then trigger quick priority triage with P: must target ACM-2!
  fireEvent.keyDown(drawer, { key: "j" });
  expect(await within(drawer).findByText("Second issue")).toBeTruthy();

  fireEvent.keyDown(window, { key: "p" });
  const triageDialog = await screen.findByRole("dialog", { name: t("triagePriorityTitle", { identifier: "ACM-2" }) });
  fireEvent.click(within(triageDialog).getByRole("button", { name: new RegExp(t("projectPriorityUrgent")) }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/id-2",
      method: "PATCH",
      body: { priority: "urgent" },
    }),
  );

  // Pressing Space now closes the drawer cleanly rather than switching back to ACM-1.
  fireEvent.keyDown(window, { key: " ", code: "Space" });
  await waitFor(() => expect(screen.queryByRole("complementary", { name: t("issuePeekDrawerLabel") })).toBeNull());
});

test("supports inline comment selection bubble annotations with consolidated feedback, resolved thread collapse/reopen, and emoji reactions", async () => {
  const bot = { ...activeAgent, id: "agent-bot-1", name: "Review Bot" };
  let rootRecord = {
    id: "c-root",
    issue_id: "id-1",
    root_id: null,
    reply_to_id: null,
    author: { type: "agent", id: bot.id },
    body: "Step 1: notify @Alice via mention://agent/agent-bot-1.\nStep 2: deploy build.",
    is_note: false,
    mentions: [],
    revision: 1,
    deleted: false,
    created_at: date,
    updated_at: date,
    attachments: [],
    resolved_at: null as string | null,
    resolved_by: null as string | null,
    reactions: [] as { emoji: string; count: number; user_ids: string[]; reacted_by_me: boolean }[],
  };
  const postedBodies: string[] = [];
  const writes: { path: string; method: string; body: unknown }[] = [];

  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method !== "GET" && !url.pathname.endsWith("/collab-ticket")) writes.push({ path: url.pathname, method, body });

    if (url.pathname === "/api/issues/id-1/comments" && method === "POST") {
      const payload = body as { body: string };
      postedBodies.push(payload.body);
      return Response.json(
        {
          comment: { ...rootRecord, id: "c-reply", body: payload.body, root_id: "c-root", reply_to_id: "c-root" },
          triggered_runs: [],
          run_inputs: [],
        },
        { status: 201 },
      );
    }
    if (url.pathname === "/api/issues/id-1/comments/c-root/resolve" && method === "PATCH") {
      const payload = body as { resolved: boolean };
      rootRecord = {
        ...rootRecord,
        resolved_at: payload.resolved ? future : null,
        resolved_by: payload.resolved ? "alice" : null,
      };
      return Response.json(rootRecord);
    }
    if (url.pathname === "/api/issues/id-1/comments/c-root/reactions" && method === "POST") {
      const payload = body as { emoji: string };
      rootRecord = {
        ...rootRecord,
        reactions: [{ emoji: payload.emoji, count: 1, user_ids: ["alice"], reacted_by_me: true }],
      };
      return Response.json({ reactions: rootRecord.reactions });
    }
    if (url.pathname === "/api/issues/id-1/comments" && method === "GET") {
      return Response.json({ comments: [rootRecord] });
    }
    return Response.json({});
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const { AgentSchema, CommentSchema } = await import("@baton/core");

  const view = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <CommentThread
          issueId="id-1"
          root={CommentSchema.parse(rootRecord)}
          replies={[]}
          agents={[AgentSchema.parse(bot)]}
          members={[{ userId: "alice", name: "Alice", email: "alice@example.test", role: "owner", avatar: "" }]}
          membersReady
          apiBase="https://baton.test"
        />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  const commentBody = document.querySelector('[data-comment-body="c-root"]')!;
  const textNode = commentBody.querySelector("p")?.firstChild ?? commentBody;

  // Simulate text selection inside comment body for quote #1 (containing @Alice and mention://).
  vi.spyOn(window, "getSelection").mockReturnValue({
    isCollapsed: false,
    anchorNode: textNode,
    focusNode: textNode,
    toString: () => "notify @Alice via mention://agent/agent-bot-1",
    removeAllRanges: vi.fn(),
  } as unknown as Selection);

  fireEvent.mouseUp(commentBody);
  fireEvent.click(await screen.findByRole("button", { name: t("commentAnnotateSelection") }));
  fill(t("commentAnnotationNoteLabel"), "Do not ping Alice directly.");
  fireEvent.click(screen.getByRole("button", { name: t("commentAnnotationAddStage") }));

  // Stage quote #2.
  vi.spyOn(window, "getSelection").mockReturnValue({
    isCollapsed: false,
    anchorNode: textNode,
    focusNode: textNode,
    toString: () => "Step 2: deploy build.",
    removeAllRanges: vi.fn(),
  } as unknown as Selection);
  fireEvent.mouseUp(commentBody);
  fireEvent.click(await screen.findByRole("button", { name: t("commentAnnotateSelection") }));
  const composers = screen.getAllByPlaceholderText(t("commentAnnotationNotePlaceholder"));
  fireEvent.change(composers[0]!, { target: { value: "Run smoke tests before deploy." } });
  fireEvent.click(screen.getByRole("button", { name: t("commentAnnotationAddStage") }));

  const tray = await screen.findByRole("region", { name: t("commentAnnotationTrayLabel") });
  expect(within(tray).getByText(t("commentAnnotationStagedCount", { count: 2 }))).toBeTruthy();

  fireEvent.click(within(tray).getByRole("button", { name: t("commentAnnotationSendConsolidated") }));
  await waitFor(() => expect(postedBodies).toHaveLength(1));
  expect(postedBodies[0]).toContain("[@Review Bot](mention://agent/agent-bot-1)");
  expect(postedBodies[0]).toContain("> notify \\@Alice via mention\\://agent/agent-bot-1");
  expect(postedBodies[0]).toContain("Do not ping Alice directly.");
  expect(postedBodies[0]).toContain("Run smoke tests before deploy.");

  // Toggle emoji reaction 👍 -> calls POST /reactions without triggering any run.
  fireEvent.click(screen.getByRole("button", { name: t("commentAddReaction") }));
  fireEvent.click(screen.getByRole("button", { name: t("commentReactionToggle", { emoji: "👍" }) }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/id-1/comments/c-root/reactions",
      method: "POST",
      body: { emoji: "👍" },
    }),
  );

  // Resolve root comment -> sends PATCH /resolve; re-render with resolved root collapses into compact bar!
  fireEvent.click(screen.getByRole("button", { name: t("commentResolveAction") }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/id-1/comments/c-root/resolve",
      method: "PATCH",
      body: { resolved: true },
    }),
  );

  view.unmount();
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <CommentThread
          issueId="id-1"
          root={CommentSchema.parse(rootRecord)}
          replies={[]}
          members={[{ userId: "alice", name: "Alice", email: "alice@example.test", role: "owner", avatar: "" }]}
          membersReady
          apiBase="https://baton.test"
        />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  const resolvedBar = document.querySelector('[data-resolved-thread="c-root"]')!;
  expect(resolvedBar).toBeTruthy();
  fireEvent.click(within(resolvedBar as HTMLElement).getByRole("button", { name: t("commentResolvedExpand") }));
  expect(screen.getByRole("button", { name: t("commentResolvedCollapse") })).toBeTruthy();
  fireEvent.click(screen.getAllByRole("button", { name: t("commentReopenAction") })[0]!);
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/id-1/comments/c-root/resolve",
      method: "PATCH",
      body: { resolved: false },
    }),
  );
});

test("supports IssuePage auto-read, Subscribers toggle, Mark as Duplicate banner, IssueWakeupsSection, and ChatWakeupsBanner", async () => {
  let issueRecord = {
    ...issue(10, "todo", { title: "Follow-up task" }),
    unread: true,
    subscribed: false,
    subscriber_ids: [] as string[],
    duplicate_of_id: null as string | null,
    duplicate_of_identifier: null as string | null,
    attachments: [],
  };
  let issueWakeups: Record<string, unknown>[] = [];
  let chatWakeups: Record<string, unknown>[] = [];
  const writes: { path: string; method: string; body: unknown }[] = [];

  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const path = url.pathname;
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method !== "GET" && !path.endsWith("/collab-ticket")) writes.push({ path, method, body });

    if (path === "/api/statuses") {
      return Response.json({ statuses: [{ key: "todo", name: "Todo", category: "unstarted", position: 0, color: "#123456", is_builtin: true }] });
    }
    if (path === "/api/workflows") {
      return Response.json({
        workflows: [{
          id: "default", name: "default", description: "", is_default: true, created_by: null, created_at: date, updated_at: date,
          steps: [{ status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null }],
        }],
      });
    }
    if (path === "/api/members") return Response.json({ members: [{ user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" }] });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/projects") return Response.json({ projects: [] });
    if (path === "/api/labels") return Response.json({ labels: [] });
    if (path === "/api/issue-types") return Response.json({ issue_types: [] });
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/agents/workload") return Response.json({ agents: [] });
    if (path === "/api/quick-actions") return Response.json({ quick_actions: [] });
    if (path === "/api/workspace/code-settings") return Response.json({ pr_sidebar_enabled: false, default_clone_root: "" });
    if (path === "/api/docs") return Response.json({ docs: [] });

    if (path === "/api/issues/ACM-10" || path === "/api/issues/id-10") {
      return Response.json(issueRecord);
    }
    if (path === "/api/issues/id-10/read" && method === "POST") {
      issueRecord = { ...issueRecord, unread: false };
      return Response.json({ issue_id: "id-10", last_read_at: date });
    }
    if (path === "/api/issues/id-10/subscribe" && method === "POST") {
      const payload = body as { subscribed: boolean };
      issueRecord = {
        ...issueRecord,
        subscribed: payload.subscribed,
        subscriber_ids: payload.subscribed ? ["alice"] : [],
      };
      return Response.json({ subscribed: issueRecord.subscribed, subscriber_ids: issueRecord.subscriber_ids });
    }
    if (path === "/api/issues/id-10/duplicate" && method === "POST") {
      const payload = body as { duplicate_of: string | null };
      issueRecord = {
        ...issueRecord,
        duplicate_of_id: payload.duplicate_of ? "id-2" : null,
        duplicate_of_identifier: payload.duplicate_of,
      };
      return Response.json(issueRecord);
    }
    if (path === "/api/issues/id-10/wakeups") {
      if (method === "POST") {
        const payload = body as { prompt: string; delay_minutes?: number };
        const created = {
          id: "wk-issue-1",
          workspace_id: workspace.id,
          issue_id: "id-10",
          chat_id: null,
          agent_id: activeAgent.id,
          created_by_type: "member",
          created_by_id: "alice",
          prompt: payload.prompt,
          fire_at: future,
          status: "pending",
          fired_run_id: null,
          failure_reason: "",
          created_at: date,
          updated_at: date,
        };
        issueWakeups = [created];
        return Response.json(created, { status: 201 });
      }
      return Response.json({ wakeups: issueWakeups });
    }
    if (path === "/api/wakeups/wk-issue-1" && method === "PATCH") {
      const payload = body as { fire_at?: string; status?: string };
      issueWakeups = issueWakeups.map(w => ({ ...w, ...payload }));
      return Response.json(issueWakeups[0]);
    }
    if (path.startsWith("/api/issues/id-10/")) {
      if (path.endsWith("/children")) return Response.json({ issues: [] });
      if (path.endsWith("/summons")) return Response.json({ summons: [] });
      if (path.endsWith("/deliverables")) return Response.json({ deliverables: [] });
      if (path.endsWith("/peer-asks")) return Response.json({ peer_asks: [] });
      if (path.endsWith("/reviews")) return Response.json({ reviews: [] });
      if (path.endsWith("/dependencies")) return Response.json({ waiting_on: [], blocking: [] });
      if (path.endsWith("/attachments")) return Response.json({ attachments: [] });
      if (path.endsWith("/environments")) return Response.json({ environments: [], specs: [] });
      if (path.endsWith("/usage")) {
        return Response.json({
          totals: { run_count: 0, retry_count: 0, input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 0, cost_usd: null, cost_missing_runs: 0 },
          by_agent: [],
        });
      }
      if (path.endsWith("/runs")) return Response.json({ runs: [], next_cursor: null });
      if (path.endsWith("/comments")) return Response.json({ comments: [] });
      if (path.endsWith("/activities")) return Response.json({ activities: [] });
    }
    if (path === "/api/chats/chat-1") {
      return Response.json({
        chat: {
          id: "chat-1",
          workspace_id: workspace.id,
          owner_user_id: "alice",
          agent_id: activeAgent.id,
          title: "Ops Chat",
          visibility: "private",
          auto_mode: false,
          next_turn_seq: 1,
          pending_draft_recovery: null,
          archived_at: null,
          created_at: date,
          updated_at: date,
        },
        messages: [],
        active_run: null,
        queued_runs: [],
        run_summaries: [],
      });
    }
    if (path === "/api/chats/chat-1/wakeups") {
      if (method === "POST") {
        const payload = body as { prompt: string };
        const created = {
          id: "wk-chat-1",
          workspace_id: workspace.id,
          issue_id: null,
          chat_id: "chat-1",
          agent_id: activeAgent.id,
          created_by_type: "member",
          created_by_id: "alice",
          prompt: payload.prompt,
          fire_at: future,
          status: "pending",
          fired_run_id: null,
          failure_reason: "",
          created_at: date,
          updated_at: date,
        };
        chatWakeups = [created];
        return Response.json(created, { status: 201 });
      }
      return Response.json({ wakeups: chatWakeups });
    }
    if (path === "/api/wakeups/wk-chat-1" && method === "PATCH") {
      chatWakeups = chatWakeups.map(w => ({ ...w, ...(body as object) }));
      return Response.json(chatWakeups[0]);
    }
    return failure("not_found", 404);
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const issueView = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <IssuePage issue="ACM-10" apiBase="https://baton.test" />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  // Opening IssuePage automatically marks unread issue as read.
  await screen.findByText("Follow-up task");
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/issues/id-10/read",
      method: "POST",
      body: undefined,
    }),
  );

  // Subscribe toggle updates subscriber count.
  fireEvent.click(screen.getByRole("button", { name: t("issueSubscribeAction") }));
  const subscribed = await screen.findByRole("button", { name: t("issueSubscribedAction") });
  expect(subscribed.getAttribute("aria-pressed")).toBe("true");
  expect(subscribed.getAttribute("title")).toBe(t("issueSubscriberCount", { count: 1 }));

  // Mark as duplicate -> shows banner -> clear duplicate.
  fireEvent.click(screen.getByRole("button", { name: t("issueAddRelation") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("issueRelationDuplicate") }));
  fill(t("issueDuplicateInputLabel"), "#ACM-2");
  fireEvent.click(screen.getByRole("button", { name: t("issueDuplicateConfirm") }));
  const dupBanner = await screen.findByTestId("issue-duplicate-banner");
  expect(within(dupBanner).getByText(t("issueDuplicateBanner", { identifier: "ACM-2" }))).toBeTruthy();
  fireEvent.click(within(dupBanner).getByRole("button", { name: t("issueDuplicateClear") }));
  await waitFor(() => expect(screen.queryByTestId("issue-duplicate-banner")).toBeNull());

  // Schedule, expand, reschedule, and cancel an issue wakeup.
  fireEvent.click(screen.getByRole("button", { name: t("issueWakeupAdd") }));
  fireEvent.change(await screen.findByLabelText(wakeupEditorCopy.issueWakeupInstruction), { target: { value: "Check deployment metrics" } });
  fireEvent.click(screen.getByRole("button", { name: t("wakeupSubmit") }));
  fireEvent.click(await screen.findByRole("button", { name: /Check deployment metrics/u }));

  fireEvent.click(await screen.findByRole("button", { name: t("wakeupReschedule30m") }));
  await waitFor(() =>
    expect(writes.some(w => w.path === "/api/wakeups/wk-issue-1" && w.method === "PATCH")).toBe(true),
  );
  fireEvent.click(screen.getByRole("button", { name: t("wakeupCancel") }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/wakeups/wk-issue-1",
      method: "PATCH",
      body: { status: "cancelled" },
    }),
  );

  issueView.unmount();

  // ChatWakeupsBanner inside ChatDetailPage schedules and cancels deferred chat wakeups!
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <ChatDetailPage id="chat-1" />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me, navigation: { pathname: `/${workspace.slug}/chats/chat-1` } },
  );

  fireEvent.click(await screen.findByRole("button", { name: t("moreActions") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("wakeupScheduleButton") }));
  const banner = await screen.findByRole("region", { name: t("chatWakeupsBannerLabel") });
  fill(t("wakeupPromptLabel"), "Ping on build completion");
  fireEvent.click(within(banner).getByRole("button", { name: t("wakeupSubmit") }));
  await within(banner).findByText("Ping on build completion");

  fireEvent.click(within(banner).getByRole("button", { name: t("wakeupCancel") }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      path: "/api/wakeups/wk-chat-1",
      method: "PATCH",
      body: { status: "cancelled" },
    }),
  );
});

test("defers a batch assignment with one status and assignee update", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo"), issue(2, "todo", { waiting_count: 1 })],
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issues/batch" && method === "POST") {
        return Response.json({ updated_ids: ["id-1", "id-2"], deleted_ids: [], skipped: [] });
      }
    },
  });
  await screen.findByRole("link", { name: "Task 1" });
  await switchLayout("issueListView");
  fireEvent.click(await screen.findByRole("checkbox", { name: t("batchSelectAll") }));
  const toolbar = await screen.findByRole("toolbar", { name: t("batchToolbarLabel") });
  fireEvent.change(within(toolbar).getByLabelText(t("batchActionAssignee")), { target: { value: `agent:${activeAgent.id}` } });
  const assignment = await screen.findByRole("dialog", { name: t("issueAssignStarts", { name: activeAgent.name }) });
  expect(writes).toEqual([]);
  fireEvent.click(within(assignment).getByRole("button", { name: t("issueAssignWithoutStart") }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/batch",
    method: "POST",
    body: { issue_ids: ["id-1", "id-2"], action: "update", assignee_type: "agent", assignee_id: activeAgent.id, status_key: "backlog" },
  }]));
});

test("batch backlog exit defers assigned issues including tasks waiting on prerequisites", async () => {
  const assignee = { type: "agent", id: activeAgent.id };
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "backlog", { assignee }), issue(2, "backlog", { assignee, waiting_count: 1 }), issue(3, "backlog")],
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issues/batch" && method === "POST") {
        return Response.json({ updated_ids: ["id-1", "id-2", "id-3"], deleted_ids: [], skipped: [] });
      }
    },
  });
  await screen.findByRole("link", { name: "Task 1" });
  await switchLayout("issueListView");
  fireEvent.click(await screen.findByRole("checkbox", { name: t("batchSelectAll") }));
  const toolbar = await screen.findByRole("toolbar", { name: t("batchToolbarLabel") });
  fireEvent.change(within(toolbar).getByLabelText(t("batchActionStatus")), { target: { value: "todo" } });
  const confirmation = await screen.findByRole("dialog", { name: t("issueBacklogStartTitle") });
  expect(within(confirmation).getByText(t("issueBacklogStartsBatch", { count: 2, status: t("statusTodo") }))).toBeTruthy();
  expect(writes).toEqual([]);
  fireEvent.click(within(confirmation).getByRole("button", { name: t("issueBacklogDefer") }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/batch",
    method: "POST",
    body: { issue_ids: ["id-1", "id-2", "id-3"], action: "update", status_key: "todo", defer_start: true },
  }]));
});

test("peek status editing confirms starting an assigned issue from backlog", async () => {
  const row = issue(1, "backlog", { assignee: { type: "agent", id: activeAgent.id } });
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [row],
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issues/id-1" && method === "PATCH") return Response.json({ ...row, status_key: "todo" });
    },
  });
  await screen.findByRole("link", { name: "Task 1" });
  fireEvent.keyDown(window, { key: "j" });
  fireEvent.keyDown(window, { key: " ", code: "Space" });
  const drawer = await screen.findByRole("complementary", { name: t("issuePeekDrawerLabel") });
  const statusButton = await within(drawer).findByRole("button", { name: t("issueStatus") });
  await waitFor(() => expect((statusButton as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(statusButton);
  const statusMenu = await screen.findByRole("menu", { name: t("issueStatus") });
  fireEvent.click(within(statusMenu).getByRole("menuitemradio", { name: t("statusTodo") }));
  const start = await screen.findByRole("dialog", { name: t("issueBacklogStartTitle") });
  expect(writes).toEqual([]);
  fireEvent.click(within(start).getByRole("button", { name: t("issueBacklogStart") }));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues/id-1", method: "PATCH", body: { status_key: "todo" } }]));
});

test("GanttView loads dependency edges with one batch /api/issues/dependencies request", async () => {
  const rows = [
    issue(1, "todo", { title: "Alpha", start_date: "2026-12-01", due_date: "2026-12-03" }),
    issue(2, "review", { title: "Beta", waiting_count: 1, start_date: "2026-12-04", due_date: "2026-12-06" }),
    issue(3, "review", { title: "Gamma", waiting_count: 1, start_date: "2026-12-07", due_date: "2026-12-09" }),
  ];
  const depPaths: string[] = [];

  mountIssues(<IssuesPage />, {
    issues: rows,
    respond: (url) => {
      if (url.pathname.endsWith("/dependencies")) {
        depPaths.push(url.pathname);
      }
      if (url.pathname === "/api/issues/dependencies") {
        return Response.json({
          edges: [
            { issue_id: "id-2", blocker_id: "id-1", state: "waiting" },
            { issue_id: "id-3", blocker_id: "id-2", state: "waiting" },
          ],
        });
      }
    },
  });

  await screen.findByRole("link", { name: "Alpha" });
  await switchLayout("issueGanttView");
  const ganttRegion = await screen.findByRole("region", { name: t("ganttViewLabel") });
  await waitFor(() => {
    expect(ganttRegion.querySelector('[data-gantt-edge="id-1->id-2"]')).toBeTruthy();
    expect(ganttRegion.querySelector('[data-gantt-edge="id-2->id-3"]')).toBeTruthy();
  });
  expect(depPaths).toEqual(["/api/issues/dependencies"]);
});
