import { createMemoryStorage } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AppShell } from "../layout/app-shell";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { activeAgent, archivedAgent, click, fill, me, setup, workspace } from "../test-support";
import { IssueSidebar } from "./issue-sidebar";
import { IssuesPage } from "./issues-page";
import { issue, labelSummary, mountIssues, project, filterPill, switchLayout, toggleFilter } from "./issue-test-support";

test("recent assignee chips and optgroup rank picks by frequency then recency, filter inactive actors, and work outside IssueViewProvider", async () => {
  const botTwo = { ...activeAgent, id: "bot-two", name: "Review Bot" };
  const botThree = { ...activeAgent, id: "bot-three", name: "Deploy Bot" };
  const botFour = { ...activeAgent, id: "bot-four", name: "Docs Bot" };
  const storage = createMemoryStorage();

  const { unmount } = mountIssues(<IssuesPage />, {
    storage,
    respond: (url, method) => {
      if (url.pathname === "/api/agents") {
        return Response.json({ agents: [activeAgent, botTwo, botThree, botFour, archivedAgent] });
      }
      if (url.pathname === "/api/members") {
        return Response.json({
          members: [
            { user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" },
            { user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" },
          ],
        });
      }
      if (url.pathname === "/api/issues" && method === "POST") return Response.json(issue(1));
    },
  });

  await screen.findByRole("region", { name: t("statusTodo") });
  click(t("issueNew"));
  const dialog = await screen.findByRole("dialog");
  const assigneeChip = () => within(dialog).getByRole("button", { name: t("issueAssignee") });
  const pickAssignee = async (optionId: string) => {
    fireEvent.click(assigneeChip());
    const menu = await within(dialog).findByRole("menu", { name: t("issueAssignee") });
    const item = menu.querySelector<HTMLButtonElement>(`[data-menu-item-id="${optionId}"]`);
    if (!item) throw new Error(`Missing assignee option ${optionId}`);
    fireEvent.click(item);
  };

  // Wait for agents to load, verify empty history renders zero recent chips and zero recent group.
  fireEvent.click(assigneeChip());
  const initialMenu = within(await within(dialog).findByRole("menu", { name: t("issueAssignee") }));
  expect(await initialMenu.findByRole("menuitemradio", { name: activeAgent.name })).toBeTruthy();
  expect(dialog.querySelectorAll("[data-recent-assignee-chip]")).toHaveLength(0);
  expect(initialMenu.queryByText(t("actorGroupRecent"))).toBeNull();
  fireEvent.keyDown(initialMenu.getByRole("menuitemradio", { name: activeAgent.name }), { key: "Escape" });

  // Pick Alice once, Review Bot twice, Dispatch Bot once, Bob once, Deploy Bot once.
  await pickAssignee("member:alice");
  await pickAssignee(`agent:${botTwo.id}`);
  await pickAssignee(`agent:${activeAgent.id}`);
  await pickAssignee(`agent:${botTwo.id}`);
  await pickAssignee("member:bob");
  await pickAssignee(`agent:${botThree.id}`);

  // Top 4 chips: Review Bot (freq 2), then Deploy Bot, Bob, Dispatch Bot (freq 1, most-recent first).
  const chips = Array.from(dialog.querySelectorAll<HTMLButtonElement>("[data-recent-assignee-chip]"));
  expect(chips.map(chip => chip.dataset.recentAssigneeChip)).toEqual([
    `agent:${botTwo.id}`,
    `agent:${botThree.id}`,
    "member:bob",
    `agent:${activeAgent.id}`,
  ]);
  expect(chips[1]?.getAttribute("aria-pressed")).toBe("true");
  expect(chips[0]?.getAttribute("aria-pressed")).toBe("false");

  // Top 5 recent group includes Alice as 5th and excludes archivedAgent.
  fireEvent.click(assigneeChip());
  const populatedMenu = within(await within(dialog).findByRole("menu", { name: t("issueAssignee") }));
  expect(populatedMenu.getByText(t("actorGroupRecent"))).toBeTruthy();
  expect(populatedMenu.queryByRole("menuitemradio", { name: archivedAgent.name })).toBeNull();
  expect(populatedMenu.getByRole("menuitemradio", { name: "Alice" })).toBeTruthy();
  fireEvent.keyDown(populatedMenu.getByRole("menuitemradio", { name: "Alice" }), { key: "Escape" });

  // Clicking a chip selects that assignee and marks aria-pressed="true".
  fireEvent.click(chips[2]!);
  expect(assigneeChip().textContent).toContain("Bob");
  const reorderedChips = Array.from(dialog.querySelectorAll<HTMLButtonElement>("[data-recent-assignee-chip]"));
  // Bob now also has frequency 2 and was picked more recently than Review Bot!
  expect(reorderedChips[0]?.dataset.recentAssigneeChip).toBe("member:bob");
  expect(reorderedChips[0]?.getAttribute("aria-pressed")).toBe("true");

  unmount();

  // Isolated IssueSidebar outside IssueViewProvider uses the memory fallback without throwing.
  const save = vi.fn().mockResolvedValue(undefined);
  const detail = {
    id: "id-99",
    number: 99,
    identifier: "ACM-99",
    title: "Isolated sidebar task",
    description: "",
    statusKey: "todo",
    priority: "none" as const,
    assignee: null,
    creator: { type: "member" as const, id: "alice" },
    projectId: null,
    parentId: null,
    startDate: null,
    dueDate: null,
    position: 1,
    revision: 1,
    titleRevision: 1,
    descriptionRevision: 1,
    createdAt: "2026-11-27T00:00:00Z",
    updatedAt: "2026-11-27T00:00:00Z",
    subIssueCount: 0,
    subIssueDoneCount: 0,
    waitingCount: 0,
    hasCancelledBlocker: false,
    startDeferred: false,
    duplicateOfId: null,
    duplicateOfIdentifier: null,
    unread: false,
    subscribed: false,
    selfCompleted: false,
    subscriberIds: [],
    labels: [],
    attachments: [],
    reactions: [],
    duplicates: [],
    doneChecks: [],
    propertyValues: {},
  };
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <IssueSidebar
          issue={detail}
          statuses={[{ key: "todo", name: "Todo", category: "unstarted", position: 0, color: "#123456", isBuiltin: true }]}
          members={[{ userId: "alice", name: "Alice", email: "alice@example.test", role: "owner", avatar: "" }]}
          agents={[]}
          squads={[]}
          projects={[]}
          membersReady
          projectsReady
          lookupFeedback={null}
          apiBase="https://baton.test"
          save={save}
        />
      </WorkspaceGuard>
    </AuthGuard>,
    {
      cachedMe: me,
      api: {
        getAgentWorkload: vi.fn().mockResolvedValue({ agents: [] }),
        listIssueTypes: vi.fn().mockResolvedValue({ issueTypes: [] }),
        listWorkflows: vi.fn().mockResolvedValue({ workflows: [] }),
        listQuickActions: vi.fn().mockResolvedValue({ quickActions: [] }),
        getWorkspaceCodeSettings: vi.fn().mockResolvedValue({ prSidebarEnabled: false }),
        listLabels: vi.fn().mockResolvedValue({ labels: [] }),
        listIssueDependencies: vi.fn().mockResolvedValue({ waitingOn: [], blocking: [] }),
        listIssueAttachments: vi.fn().mockResolvedValue({ attachments: [] }),
        getIssueUsage: vi.fn().mockResolvedValue({
          totals: {
            runCount: 0, retryCount: 0, inputTokens: 0, outputTokens: 0,
            cacheReadTokens: 0, cacheWriteTokens: 0, totalTokens: 0, costUsd: null, costMissingRuns: 0,
          },
          byAgent: [],
        }),
      },
    },
  );
  const picker = await screen.findByRole("button", { name: t("issueAssignee") });
  fireEvent.click(picker);
  fireEvent.click(await screen.findByRole("menuitemradio", { name: "Alice" }));
  await waitFor(() => expect(save).toHaveBeenCalledWith({ assignee: { type: "member", id: "alice" } }));
  await waitFor(() => expect(picker).toHaveProperty("disabled", false));
  fireEvent.click(picker);
  const menu = within(await screen.findByRole("menu", { name: t("issueAssignee") }));
  expect(menu.getByText(t("actorGroupRecent"))).toBeTruthy();
  expect(menu.getAllByRole("menuitemradio", { name: "Alice" })).toHaveLength(1);
});

test("createdWindow and updatedWindow filters narrow board issues, clear cleanly, and persist in saved views", async () => {
  const now = Date.now();
  const twoHoursAgo = new Date(now - 2 * 60 * 60 * 1000).toISOString();
  const threeDaysAgo = new Date(now - 3 * 24 * 60 * 60 * 1000).toISOString();
  const twentyDaysAgo = new Date(now - 20 * 24 * 60 * 60 * 1000).toISOString();

  const savedViews: Record<string, unknown>[] = [];
  const { reads, writes } = mountIssues(<IssuesPage />, {
    issues: [
      issue(1, "todo", { title: "Freshly updated", created_at: threeDaysAgo, updated_at: twoHoursAgo }),
      issue(2, "todo", { title: "Created days ago", created_at: threeDaysAgo, updated_at: threeDaysAgo }),
      issue(3, "todo", { title: "Twenty days old", created_at: twentyDaysAgo, updated_at: twentyDaysAgo }),
    ],
    respond: (url, method, body) => {
      if (url.pathname === "/api/issue-views" && method === "GET") {
        return Response.json({ views: savedViews });
      }
      if (url.pathname === "/api/issue-views" && method === "POST") {
        const payload = body as { name: string; layout: string; filters: Record<string, unknown> };
        const created = {
          id: "view-window-1",
          name: payload.name,
          project_id: null,
          layout: payload.layout,
          filters: payload.filters,
          unavailable_filters: [],
          shared: false,
          owner: { id: "alice", name: "Alice" },
          mine: true,
          created_at: twoHoursAgo,
          updated_at: twoHoursAgo,
        };
        savedViews.push(created);
        return Response.json(created, { status: 201 });
      }
    },
  });

  expect(await screen.findByRole("link", { name: "Freshly updated" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "Created days ago" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "Twenty days old" })).toBeTruthy();

  expect(screen.queryByRole("button", { name: t("issueClearFilters") })).toBeNull();
  await toggleFilter("createdAt", t("dateWindow7d"));
  await waitFor(() => expect(reads.some(url => url.searchParams.get("created_window") === "7d")).toBe(true));
  await waitFor(() => expect(screen.queryByRole("link", { name: "Twenty days old" })).toBeNull());
  expect(screen.getByRole("link", { name: "Created days ago" })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("issueClearFilters") })).toBeTruthy();

  await toggleFilter("updatedAt", t("dateWindow24h"));
  await waitFor(() => expect(reads.some(url =>
    url.searchParams.get("created_window") === "7d" && url.searchParams.get("updated_window") === "24h",
  )).toBe(true));
  await waitFor(() => expect(screen.queryByRole("link", { name: "Created days ago" })).toBeNull());
  expect(screen.getByRole("link", { name: "Freshly updated" })).toBeTruthy();

  // Save current view and verify wire keys created_window / updated_window.
  click(t("viewMenu"));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("viewSave") }));
  const saveDialog = await screen.findByRole("dialog", { name: t("viewSaveTitle") });
  fill(t("viewName"), "Recent Triage");
  within(saveDialog).getByRole("button", { name: t("save") }).click();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes[0]).toMatchObject({
    path: "/api/issue-views",
    method: "POST",
    body: {
      name: "Recent Triage",
      filters: {
        created_window: "7d",
        updated_window: "24h",
      },
    },
  });

  // Clear filters -> all 3 issues return and controls reset.
  click(t("issueClearFilters"));
  expect(await screen.findByRole("link", { name: "Twenty days old" })).toBeTruthy();
  expect(filterPill("createdAt", t("dateWindow7d"))).toBeNull();
  expect(filterPill("updatedAt", t("dateWindow24h"))).toBeNull();

  // Re-apply the saved view -> both window filters restore!
  fireEvent.click(screen.getByRole("button", { name: t("viewMenuModified", { name: "Recent Triage" }) }));
  fireEvent.click(await screen.findByRole("menuitemradio", { name: "Recent Triage" }));
  await waitFor(() => expect(filterPill("createdAt", t("dateWindow7d"))).toBeTruthy());
  expect(filterPill("updatedAt", t("dateWindow24h"))).toBeTruthy();
  await waitFor(() => expect(screen.queryByRole("link", { name: "Twenty days old" })).toBeNull());
});

test("? opens KeyboardShortcutsDialog and G-chords navigate without triggering single-key P triage dialog", async () => {
  const { navigation } = mountIssues(
    <AppShell>
      <IssuesPage />
    </AppShell>,
    {
      issues: [issue(1, "todo", { title: "Chord safety issue" })],
      navigation: { pathname: "/acme-inc/issues" },
      respond: url => {
        if (url.pathname === "/api/inbox") return Response.json({ items: [], unread_count: 0 });
        if (url.pathname === "/api/reviews/mine") return Response.json({ reviews: [] });
        if (url.pathname === "/api/pins") return Response.json({ pins: [] });
        if (url.pathname === "/api/chats") return Response.json({ chats: [], next_cursor: null });
      },
    },
  );

  const cardLink = await screen.findByRole("link", { name: "Chord safety issue" });
  const card = cardLink.closest("li")!;

  // Open ? shortcuts cheat sheet (Shift + ?).
  fireEvent.keyDown(window, { key: "?", shiftKey: true });
  const helpDialog = await screen.findByRole("dialog", { name: t("shortcutsDialogTitle") });
  expect(within(helpDialog).getByText(t("shortcutsGroupGlobal"))).toBeTruthy();
  expect(within(helpDialog).getByText(t("shortcutsGroupNavigation"))).toBeTruthy();
  expect(within(helpDialog).getByText(t("shortcutsGroupIssueTriage"))).toBeTruthy();
  expect(within(helpDialog).getByText(t("shortcutIssueFocusMove"))).toBeTruthy();
  within(helpDialog).getByRole("button", { name: t("close") }).click();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  // Focus issue with J, then press G -> P: must navigate to /acme-inc/projects and NEVER open P priority dialog!
  fireEvent.keyDown(window, { key: "j" });
  expect(card.getAttribute("data-keyboard-focused")).toBe("true");

  fireEvent.keyDown(window, { key: "g" });
  fireEvent.keyDown(window, { key: "p" });
  expect(navigation.push).toHaveBeenCalledWith("/acme-inc/projects");
  expect(screen.queryByRole("dialog")).toBeNull();

  // G -> N navigates to inbox.
  fireEvent.keyDown(window, { key: "g" });
  fireEvent.keyDown(window, { key: "n" });
  expect(navigation.push).toHaveBeenCalledWith("/acme-inc/inbox");
});

test("suppresses keyboard shortcuts inside inputs and during IME composition", async () => {
  const { navigation } = mountIssues(
    <AppShell>
      <IssuesPage />
    </AppShell>,
    {
      issues: [issue(1, "todo", { title: "IME guarded issue" })],
      navigation: { pathname: "/acme-inc/issues" },
      respond: url => {
        if (url.pathname === "/api/inbox") return Response.json({ items: [], unread_count: 0 });
        if (url.pathname === "/api/reviews/mine") return Response.json({ reviews: [] });
        if (url.pathname === "/api/pins") return Response.json({ pins: [] });
        if (url.pathname === "/api/chats") return Response.json({ chats: [], next_cursor: null });
      },
    },
  );

  const card = (await screen.findByRole("link", { name: "IME guarded issue" })).closest("li")!;
  const searchInput = screen.getByPlaceholderText(t("issueSearch")) as HTMLInputElement;
  searchInput.focus();

  for (const key of ["j", "c", "p", "g", "?"]) {
    fireEvent.keyDown(searchInput, { key, shiftKey: key === "?" });
  }
  expect(card.getAttribute("data-keyboard-focused")).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(navigation.push).not.toHaveBeenCalled();

  searchInput.blur();

  // IME composition events (isComposing and keyCode 229) on window are ignored.
  fireEvent.keyDown(window, { key: "j", isComposing: true });
  fireEvent.keyDown(window, { key: "c", keyCode: 229 });
  expect(card.getAttribute("data-keyboard-focused")).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("supports J/K focus across board/swimlane/list, Enter/Esc/C, and S/A/P/L quick triage with handoff preservation", async () => {
  const rows = [
    issue(1, "todo", { title: "First task", project_id: project.id }),
    issue(2, "todo", { title: "Second task", labels: [labelSummary("bug")] }),
  ];

  const { writes, navigation } = mountIssues(<IssuesPage />, {
    issues: rows,
    handoff: "done",
    respond: (url, method, body) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issues/id-1" && method === "PATCH") {
        const patch = body as Record<string, unknown>;
        Object.assign(rows[0]!, patch);
        return Response.json(rows[0]);
      }
      if (url.pathname === "/api/issues/id-2" && method === "PATCH") {
        const patch = body as Record<string, unknown>;
        if (Array.isArray(patch.label_ids)) {
          rows[1]!.labels = (patch.label_ids as string[]).map(labelSummary);
        }
        return Response.json(rows[1]);
      }
      if (url.pathname === "/api/issues/id-1/move" && method === "POST") {
        rows[0]!.status_key = "done";
        return Response.json({ ...rows[0], status_key: "done", rebalanced: false });
      }
    },
  });

  const firstCard = () => screen.getByRole("link", { name: "First task" }).closest("li")!;
  const secondCard = () => screen.getByRole("link", { name: "Second task" }).closest("li")!;
  await screen.findByRole("link", { name: "First task" });

  // J focuses first card, J again focuses second card, K returns to first, Escape clears focus.
  fireEvent.keyDown(window, { key: "j" });
  expect(firstCard().getAttribute("data-keyboard-focused")).toBe("true");
  expect(firstCard().className).toContain("ring-2");
  expect(firstCard().className).toContain("ring-action");

  fireEvent.keyDown(window, { key: "j" });
  expect(secondCard().getAttribute("data-keyboard-focused")).toBe("true");
  expect(firstCard().getAttribute("data-keyboard-focused")).toBeNull();

  fireEvent.keyDown(window, { key: "k" });
  expect(firstCard().getAttribute("data-keyboard-focused")).toBe("true");

  fireEvent.keyDown(window, { key: "Escape" });
  expect(firstCard().getAttribute("data-keyboard-focused")).toBeNull();

  // Switch to Swimlane and List views -> J still highlights visible card/row!
  await switchLayout("issueSwimlaneView");
  await screen.findByRole("region", { name: t("swimlaneBoardLabel") });
  fireEvent.keyDown(window, { key: "j" });
  expect(firstCard().getAttribute("data-keyboard-focused")).toBe("true");

  await switchLayout("issueListView");
  expect(firstCard().getAttribute("data-keyboard-focused")).toBe("true");
  expect(firstCard().className).toContain("ring-action");

  // Switch back to Board view; Enter opens focused issue unless an interactive button is focused.
  await switchLayout("issueBoardView");
  const newBtn = screen.getByRole("button", { name: t("issueNew") });
  newBtn.focus();
  fireEvent.keyDown(newBtn, { key: "Enter" });
  expect(navigation.push).not.toHaveBeenCalled();
  newBtn.blur();

  fireEvent.keyDown(window, { key: "Enter" });
  expect(navigation.push).toHaveBeenCalledWith("/acme-inc/issues/ACM-1");

  // C opens CreateIssueDialog.
  fireEvent.keyDown(window, { key: "c" });
  const createDialog = await screen.findByRole("dialog", { name: t("issueNew") });
  within(createDialog).getByRole("button", { name: t("cancel") }).click();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  // P updates priority on ACM-1.
  fireEvent.keyDown(window, { key: "p" });
  const priorityDialog = await screen.findByRole("dialog", { name: t("triagePriorityTitle", { identifier: "ACM-1" }) });
  fireEvent.click(within(priorityDialog).getByRole("button", { name: t("issuePriorityHigh") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({
    path: "/api/issues/id-1",
    method: "PATCH",
    body: { priority: "high" },
  });

  // A updates assignee on ACM-1 and records recent pick.
  fireEvent.keyDown(window, { key: "a" });
  const assigneeDialog = await screen.findByRole("dialog", { name: t("triageAssigneeTitle", { identifier: "ACM-1" }) });
  const assigneeSelect = within(assigneeDialog).getByLabelText(t("issueAssignee"));
  await within(assigneeSelect).findByRole("option", { name: activeAgent.name });
  fireEvent.change(assigneeSelect, { target: { value: `agent:${activeAgent.id}` } });
  const assignment = await screen.findByRole("dialog", { name: t("issueAssignStarts", { name: activeAgent.name }) });
  expect(writes.at(-1)?.body).toEqual({ priority: "high" });
  fireEvent.click(within(assignment).getByRole("button", { name: t("cancel") }));
  expect(screen.queryByRole("dialog", { name: t("issueAssignStarts", { name: activeAgent.name }) })).toBeNull();
  expect(assigneeSelect).toHaveProperty("value", "");
  fireEvent.change(assigneeSelect, { target: { value: `agent:${activeAgent.id}` } });
  const confirmedAssignment = await screen.findByRole("dialog", { name: t("issueAssignStarts", { name: activeAgent.name }) });
  fireEvent.click(within(confirmedAssignment).getByRole("button", { name: t("issueAssignAndStart") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({
    path: "/api/issues/id-1",
    method: "PATCH",
    body: { assignee: { type: "agent", id: activeAgent.id } },
  });

  // S on ACM-1 (in custom workflow with handoff on "done") opens Status triage -> selecting Done opens HandoffConfirm!
  // Wait: ACM-1 now has assignee set; clear or note handoffTarget triggers when moving to step with handler != current assignee ("alice").
  fireEvent.keyDown(window, { key: "s" });
  const statusDialog = await screen.findByRole("dialog", { name: t("triageStatusTitle", { identifier: "ACM-1" }) });
  fireEvent.click(within(statusDialog).getByRole("button", { name: t("statusDone") }));
  const handoffDialog = await screen.findByRole("dialog", { name: t("issueConfirmMove") });
  expect(within(handoffDialog).getByText(t("issueHandoffMove", { member: "Alice", status: t("statusDone") }))).toBeTruthy();
  within(handoffDialog).getByRole("button", { name: t("issueConfirmMove") }).click();
  await waitFor(() => expect(writes.some(w => w.path === "/api/issues/id-1/move" && w.method === "POST")).toBe(true));

  // ACM-1 moved to Done (column 2), so Second task in Todo (column 1) is now previous in visual order -> K focuses ACM-2!
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  fireEvent.keyDown(window, { key: "k" });
  expect(secondCard().getAttribute("data-keyboard-focused")).toBe("true");
  fireEvent.keyDown(window, { key: "l" });
  const labelsDialog = await screen.findByRole("dialog", { name: t("triageLabelsTitle", { identifier: "ACM-2" }) });
  const picker = await within(labelsDialog).findByRole("group", { name: t("labelPicker") });
  fireEvent.click(within(picker).getByRole("button", { name: "UI" }));
  within(labelsDialog).getByRole("button", { name: t("save") }).click();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({
    path: "/api/issues/id-2",
    method: "PATCH",
    body: { label_ids: ["bug", "ui"] },
  });
});

test("board quick status triage lists every workflow status including current, focuses it, and closes without request when re-selected", async () => {
  const rows = [
    issue(1, "in_progress", { title: "Active board task", project_id: project.id }),
  ];

  const { writes } = mountIssues(<IssuesPage />, {
    issues: rows,
    handoff: "done",
    respond: (url) => {
      if (url.pathname === "/api/statuses") {
        return Response.json({
          statuses: [
            { key: "backlog", name: "Backlog", category: "backlog", position: 0, color: "#cbd5e1", is_builtin: true },
            { key: "todo", name: "Todo", category: "unstarted", position: 1, color: "#94a3b8", is_builtin: true },
            { key: "in_progress", name: "In Progress", category: "started", position: 2, color: "#3b82f6", is_builtin: true },
            { key: "done", name: "Done", category: "done", position: 3, color: "#10b981", is_builtin: true },
          ],
        });
      }
      if (url.pathname === "/api/workflows") {
        const customSteps = [
          { status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
          { status_key: "in_progress", position: 1, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
          { status_key: "done", position: 2, handler: { type: "member", id: "alice" }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
        ];
        const defaultSteps = [
          { status_key: "backlog", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
          ...customSteps.map((step, idx) => ({ ...step, position: idx + 1, handler: { type: "none", id: null } })),
        ];
        return Response.json({
          workflows: [
            { id: "default", name: "Default", description: "", is_default: true, created_by: null, created_at: "2026-12-01T10:00:00Z", updated_at: "2026-12-01T10:00:00Z", steps: defaultSteps },
            { id: "custom", name: "Custom", description: "", is_default: false, created_by: null, created_at: "2026-12-01T10:00:00Z", updated_at: "2026-12-01T10:00:00Z", steps: customSteps },
          ],
        });
      }
    },
  });

  await screen.findByRole("link", { name: "Active board task" });
  fireEvent.keyDown(window, { key: "j" });
  fireEvent.keyDown(window, { key: "s" });

  const statusDialog = await screen.findByRole("dialog", { name: t("triageStatusTitle", { identifier: "ACM-1" }) });
  const todoBtn = within(statusDialog).getByRole("button", { name: t("statusTodo") });
  const currentBtn = within(statusDialog).getByRole("button", { name: t("statusInProgress") });
  const doneBtn = within(statusDialog).getByRole("button", { name: t("statusDone") });

  // Custom workflow omits backlog; current status is checked and focused initially.
  expect(within(statusDialog).queryByRole("button", { name: t("statusBacklog") })).toBeNull();
  expect(currentBtn.getAttribute("aria-current")).toBe("true");
  expect(currentBtn.querySelector("svg")).toBeTruthy();
  expect(todoBtn.getAttribute("aria-current")).toBeNull();
  expect(doneBtn.getAttribute("aria-current")).toBeNull();
  await waitFor(() => expect(document.activeElement).toBe(currentBtn));

  // Re-selecting current status closes without issuing a move/patch request.
  fireEvent.click(currentBtn);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: t("triageStatusTitle", { identifier: "ACM-1" }) })).toBeNull());
  expect(writes).toHaveLength(0);
});
