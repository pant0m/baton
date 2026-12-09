import { Menu } from "@baton/ui";
import { createMemoryStorage } from "@baton/core";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { expect, test } from "vitest";
import { formatRelativeTime, t } from "../i18n";
import { activeAgent, archivedAgent, click, fill, me, workspace } from "../test-support";
import { IssuePage } from "./issue-page";
import { IssueBoard, IssuesPage } from "./issues-page";
import { currentLayoutPressed, failure, issue, labelSummary, membersWithoutHandler, mountIssues, project, switchLayout, toggleFilter } from "./issue-test-support";

const todo = () => screen.getByRole("region", { name: t("statusTodo") });
const done = () => screen.getByRole("region", { name: t("statusDone") });
const columnNames = () => screen.getAllByRole("region").filter(region => within(region).queryByRole("list"))
  .map(region => within(region).getByRole("heading").textContent);

const moveButton = (number: number) => screen.getByRole("button", {
  name: t("issueContextMenu", { name: `ACM-${number}` }),
});

async function openCardMenu(number: number) {
  fireEvent.click(moveButton(number));
  return within(await screen.findByRole("menu", { name: t("issueContextMenu", { name: `ACM-${number}` }) }));
}

async function moves(number: number) {
  const menu = await openCardMenu(number);
  fireEvent.click(menu.getByRole("menuitem", { name: t("issueActionMove") }));
  return within(await screen.findByRole("menu", { name: t("issueActionMove") }));
}

async function toggleColumn(name: string) {
  click(t("issueDisplayButton"));
  const dialog = await screen.findByRole("dialog", { name: t("issueDisplayButton") });
  fireEvent.click(await within(dialog).findByRole("button", { name }));
  fireEvent.keyDown(dialog, { key: "Escape" });
}

test("default board footer shows the assignee and update time and skips unset priority", async () => {
  const updated = new Date(Date.now() - 14 * 60 * 60 * 1000).toISOString();
  mountIssues(<IssuesPage />, { issues: [issue(1, "todo", { updated_at: updated, assignee: { type: "member", id: "alice" } })] });
  const card = within((await screen.findByRole("link", { name: "Task 1" })).closest("li")!);
  expect(card.getByText("Alice")).toBeTruthy();
  expect(card.getByText(`更新于 ${formatRelativeTime(updated)}`).getAttribute("datetime")).toBe(updated);
  expect(card.queryByText(t("issuePriorityNone"))).toBeNull();
});

test.each(["board", "list", "table"])("the %s opens the same issue actions from the row and the button", async layout => {
  const storage = createMemoryStorage();
  storage.setItem(`baton.issue-view.${workspace.id}.${me.user.id}`, JSON.stringify({ state: { view: layout }, version: 0 }));
  mountIssues(<IssuesPage />, { storage, issues: [issue(1)] });
  const link = await screen.findByRole("link", { name: "Task 1" });
  const row = link.closest(layout === "table" ? "tr" : "li")!;
  expect(row).toBeTruthy();
  const trigger = within(row).getByRole("button", { name: "ACM-1 的任务操作" });
  fireEvent.contextMenu(row, { clientX: 40, clientY: 60 });
  const menu = await screen.findByRole("menu", { name: trigger.getAttribute("aria-label")! });
  const labels = () => within(menu).getAllByRole("menuitem").map(item => item.textContent);
  const contextLabels = labels();
  for (const label of ["重命名任务", "创建子任务", t("issueStatus"), t("issuePriority"), t("issueAssignee"), "关系", "移动", t("issueDelete")]) {
    expect(within(menu).getByRole("menuitem", { name: label })).toBeTruthy();
  }
  fireEvent.keyDown(menu, { key: "Escape" });
  expect(document.activeElement).toBe(trigger);
  fireEvent.click(trigger);
  const reopened = await screen.findByRole("menu");
  expect(within(reopened).getAllByRole("menuitem").map(item => item.textContent)).toEqual(contextLabels);
});

test("context menu status changes and deletion wait for confirmation", async () => {
  const fields = { project_id: project.id };
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", fields)], handoff: "done",
    respond: (_url, method) => method === "POST" ? Response.json({ ...issue(1, "done", fields), rebalanced: false })
      : method === "DELETE" ? new Response(null, { status: 204 }) : undefined,
  });
  const link = await screen.findByRole("link", { name: "Task 1" });
  fireEvent.contextMenu(link);
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueStatus") }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: t("statusDone") }));
  const handoff = await screen.findByRole("dialog");
  expect(within(handoff).getByText(t("issueHandoffMove", { member: "Alice", status: t("statusDone") }))).toBeTruthy();
  expect(writes).toEqual([]);
  fireEvent.click(within(handoff).getByRole("button", { name: t("issueConfirmMove") }));
  const moved = await within(done()).findByRole("link", { name: "Task 1" });
  await waitFor(() => expect(writes[0]?.path).toBe("/api/issues/id-1/move"));

  fireEvent.contextMenu(moved);
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueDelete") }));
  const deletion = await screen.findByRole("dialog", { name: t("issueConfirmDelete") });
  expect(writes).toHaveLength(1);
  fireEvent.click(within(deletion).getByRole("button", { name: t("issueConfirmDelete") }));
  await waitFor(() => expect(writes[1]).toMatchObject({ path: "/api/issues/id-1", method: "DELETE" }));
});

test("context menu runs a workspace or private quick action on the issue", async () => {
  const action = (id: string, name: string, visibility: string) => ({
    id, workspace_id: workspace.id, name, description: "", prompt: name, target_agent_id: null, target_squad_id: null,
    target_status_key: "", visibility, use_count: 0, created_by: me.user.id, created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z",
  });
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1)],
    respond: (url, method) => url.pathname === "/api/quick-actions" ? Response.json({ quick_actions: [action("qa-1", "Summarize", "workspace"), action("qa-2", "Mine", "private")] })
      : url.pathname === "/api/issues/id-1/quick-actions/qa-2/run" && method === "POST" ? Response.json({ comment_id: "c-1", moved_status_key: "review" })
        : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  const menu = await openCardMenu(1);
  fireEvent.click(await menu.findByRole("menuitem", { name: t("issueQuickActionsHeading") }));
  const actions = within(await screen.findByRole("menu", { name: t("issueQuickActionsHeading") }));
  fireEvent.click(actions.getByRole("menuitem", { name: "Mine" }));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues/id-1/quick-actions/qa-2/run", method: "POST", body: undefined }]));
  expect(await screen.findByText(t("issueQuickActionsMoved", { name: "Mine", status: "Review" }))).toBeTruthy();
});

test("board columns follow Default workflow order and hide cancelled by default", async () => {
  const { reads } = mountIssues(<IssuesPage />, { issues: [issue(1, "todo", { priority: "unrecognized",
    assignee: { type: "member", id: "departed" }, sub_issue_count: 4, sub_issue_done_count: 2 })] });
  const link = await screen.findByRole("link", { name: "Task 1" });
  expect(link.getAttribute("href")).toBe("/acme-inc/issues/ACM-1");
  expect(columnNames()).toEqual([t("statusTodo"), "Review", t("statusDone")]);
  expect(within(todo()).getByText("ACM-1")).toBeTruthy();
  expect(within(todo()).getByText(t("issueUnknownPriority"))).toBeTruthy();
  expect(await within(todo()).findByText(t("issueFormerMember"))).toBeTruthy();
  expect(within(todo()).getByText("2/4")).toBeTruthy();
  expect(reads.filter(url => url.pathname === "/api/issues").map(url => url.searchParams.get("status_key")).sort())
    .toEqual(["done", "review", "todo"]);
  expect(screen.queryByRole("region", { name: t("issueOtherStatuses") })).toBeNull();
});

test("fixed project shows populated other statuses, supports moving out and has no filter for project", async () => {
  const { writes } = mountIssues(<IssueBoard projectId={project.id} />, {
    issues: [issue(1, "review", { project_id: project.id }), issue(2, "todo", { project_id: project.id })],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1, "done", { project_id: project.id }), rebalanced: false }) : undefined,
  });
  const group = await screen.findByRole("region", { name: t("issueOtherStatuses") });
  expect(within(group).getByRole("link", { name: "Task 1" })).toBeTruthy();
  click(t("issueFilterButton"));
  const menu = await screen.findByRole("dialog", { name: t("issueFilterButton") });
  expect(within(menu).queryByRole("button", { name: t("issueFilterFacetProject") })).toBeNull();
  fireEvent.keyDown(menu, { key: "Escape" });
  expect((await moves(2)).queryByRole("menuitem", { name: movedTo("Review") })).toBeNull();
  fireEvent.keyDown(screen.getByRole("menu", { name: t("issueActionMove") }), { key: "Escape" });
  fireEvent.keyDown(screen.getByRole("menu", { name: t("issueContextMenu", { name: "ACM-2" }) }), { key: "Escape" });
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]));
  await waitFor(() => expect(screen.queryByRole("region", { name: t("issueOtherStatuses") })).toBeNull());
});

test.each(["board", "list"])("the %s move menu reorders a handoff step without confirming", async view => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1), issue(2), issue(3, "todo", { project_id: project.id })],
    handoff: "todo",
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(3, "todo", { project_id: project.id }), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 3" });
  if (view === "list") await switchLayout("issueListView");
  fireEvent.click((await moves(3)).getByRole("menuitem", { name: t("moveUp", { name: "ACM-3" }) }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-3/move", method: "POST", body: { status_key: "todo", before_id: "id-1", after_id: "id-2" },
  }]));
  expect(within(todo()).getAllByRole("link").map(link => link.textContent)).toEqual(["Task 1", "Task 3", "Task 2"]);
  expect(screen.queryByRole("dialog")).toBeNull();
});

function movedTo(status: string) {
  return t("issueMoveToTop", { status });
}

test.each([false, true])("cross-status moves are refused for the card's own workflow (project pending: %s)", async (pending) => {
  const fields = { project_id: project.id };
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", fields), issue(2)],
    respond: (url, method) => {
      if (pending && url.pathname === "/api/projects") return new Promise<Response>(() => {});
      if (method === "POST") return Response.json({ ...issue(1, "todo", fields), rebalanced: false });
    },
  });
  await screen.findByRole("link", { name: "Task 1" });
  const menu = await moves(1);
  expect(menu.queryByRole("menuitem", { name: movedTo("Review") })).toBeNull();
  const down = menu.getByRole("menuitem", { name: t("moveDown", { name: "ACM-1" }) });
  if (pending) expect(menu.queryByRole("menuitem", { name: movedTo(t("statusDone")) })).toBeNull();
  else expect(menu.getByRole("menuitem", { name: movedTo(t("statusDone")) })).toBeTruthy();
  fireEvent.click(down);
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "todo", before_id: "id-2", after_id: null },
  }]));
});

test.each([false, true])("refusal rolls back and announces the reason (user moved focus: %s)", async movedFocus => {
  let refuse: (response: Response) => void = () => {};
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1)],
    respond: (_, method) => method === "POST" ? new Promise<Response>(resolve => { refuse = resolve; }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]));
  expect(within(done()).getByRole("link", { name: "Task 1" })).toBeTruthy();
  expect(document.activeElement).toBe(moveButton(1));
  const search = screen.getByLabelText(t("issueSearch"));
  if (movedFocus) search.focus();
  refuse(failure("stale_neighbours"));
  const feedback = await screen.findByText(t("errorStaleNeighbours"));
  expect(feedback.closest("[aria-live=polite]")).toBeTruthy();
  expect(within(todo()).getByRole("link", { name: "Task 1" })).toBeTruthy();
  expect(document.activeElement).toBe(movedFocus ? search : moveButton(1));
  click(t("close"));
  expect(screen.queryByText(t("errorStaleNeighbours"))).toBeNull();
});

test("handoff names the member and target, cancel preserves placement, and confirm sends the request", async () => {
  const fields = { project_id: project.id };
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", fields)], handoff: "done",
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1, "done", fields), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  expect(within(await screen.findByRole("dialog")).getByText(t("issueHandoffMove", {
    member: "Alice", status: t("statusDone"),
  }))).toBeTruthy();
  click(t("cancel"));
  expect(writes).toHaveLength(0);
  expect(within(todo()).getByRole("link", { name: "Task 1" })).toBeTruthy();
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  click(t("issueConfirmMove"));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]));
});

test("filters combine in a debounced API query and clearing restores the full board", async () => {
  const { reads } = mountIssues(<IssuesPage />);
  await screen.findByRole("region", { name: t("statusDone") });
  await toggleFilter("issueFilterFacetProject", project.name);
  await toggleFilter("issueFilterFacetAssignee", t("issueUnassigned"));
  await toggleFilter("issueFilterFacetPriority", t("issuePriorityHigh"));
  await toggleFilter("issueFilterFacetStatus", t("statusDone"));
  fill(t("issueSearch"), "report");
  expect(reads.some(url => url.searchParams.has("q"))).toBe(false);
  await waitFor(() => expect(reads.some(url => {
    const params = url.searchParams;
    return params.get("q") === "report" && params.get("project_id") === project.id && params.get("assignee") === "none" &&
      params.get("priority") === "high" && params.get("status_key") === "done";
  })).toBe(true));
  expect(screen.queryByRole("region", { name: t("statusTodo") })).toBeNull();
  click(t("issueClearFilters"));
  expect(await screen.findByRole("region", { name: t("statusTodo") })).toBeTruthy();
  expect(screen.getByLabelText(t("issueSearch"))).toHaveProperty("value", "");
});

test("one compact toolbar holds the heading, saved views, search, filters, display and new issue without duplicate layout buttons", async () => {
  mountIssues(<IssuesPage />);
  await screen.findByRole("region", { name: t("statusDone") });
  const toolbar = within(screen.getByRole("group", { name: t("issueToolbar") }));
  expect(toolbar.getByRole("heading", { name: t("issues") })).toBeTruthy();
  expect(toolbar.getByRole("searchbox", { name: t("issueSearch") })).toBeTruthy();
  expect(toolbar.queryByRole("combobox")).toBeNull();
  for (const name of [t("issueStatusFilter"), t("issueColumns"), t("issueClearFilters"),
    t("issueBoardView"), t("issueListView"), t("issueTableView"), t("issueSwimlaneView"), t("issueGanttView")]) {
    expect(toolbar.queryByRole("button", { name })).toBeNull();
  }
  for (const name of [t("issueFilterButton"), t("issueDisplayButton"), t("viewMenu"), t("issueNew")]) {
    expect(toolbar.getByRole("button", { name })).toBeTruthy();
  }
});

test("view choice and shown or hidden columns persist, and the list follows workflow order", async () => {
  const storage = createMemoryStorage();
  const issues = [issue(3, "done"), issue(1), issue(2, "review")];
  const first = mountIssues(<IssuesPage />, { storage, issues });
  await screen.findByRole("link", { name: "Task 3" });
  await toggleColumn(t("statusCancelled"));
  expect(await screen.findByRole("region", { name: t("statusCancelled") })).toBeTruthy();
  await toggleColumn(t("statusDone"));
  await switchLayout("issueListView");
  first.unmount();
  mountIssues(<IssuesPage />, { storage, issues });
  await screen.findByRole("link", { name: "Task 2" });
  expect(columnNames()).toEqual([t("statusTodo"), "Review", t("statusCancelled")]);
  expect(await currentLayoutPressed("issueListView")).toBe("true");
  expect(screen.queryByRole("button", { name: t("issueDrag", { name: "ACM-1" }) })).toBeNull();
});

test.each(["board", "list"])("paging uses the next cursor in %s view and a failing column retries independently", async view => {
  let failed = true;
  const { reads } = mountIssues(<IssuesPage />, {
    respond: url => {
      if (url.pathname !== "/api/issues") return;
      const params = url.searchParams;
      if (params.get("status_key") === "todo") return Response.json(params.has("cursor")
        ? { issues: [issue(2)], next_cursor: null } : { issues: [issue(1)], next_cursor: "a+/=" });
      if (params.get("status_key") === "done" && failed) return failure("request_failed", 500);
    },
  });
  await screen.findByRole("link", { name: "Task 1" });
  if (view === "list") await switchLayout("issueListView");
  expect(within(todo()).getByText("1+")).toBeTruthy();
  fireEvent.click(within(todo()).getByRole("button", { name: t("issueLoadMore") }));
  expect(await within(todo()).findByRole("link", { name: "Task 2" })).toBeTruthy();
  expect(reads.some(url => url.searchParams.get("cursor") === "a+/=")).toBe(true);
  failed = false;
  fireEvent.click(await within(done()).findByRole("button", { name: t("retry") }));
  expect(await within(done()).findByText(t("issueColumnEmpty"))).toBeTruthy();
});

test("the move menu can move a card to the top of a legal status hidden by a filter", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1), issue(2, "done"), issue(3)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1, "done"), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  await toggleFilter("issueFilterFacetStatus", t("statusTodo"));
  expect(screen.queryByRole("region", { name: t("statusDone") })).toBeNull();
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]));
  const message = await screen.findByText(t("issueMoved", { name: "ACM-1", status: t("statusDone") }));
  expect(message.closest("[aria-live=polite]")).toBeTruthy();
  expect(document.activeElement).toBe(moveButton(3));
});

test("move down restores focus to the reordered card", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1), issue(2), issue(3)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 3" });
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: t("moveDown", { name: "ACM-1" }) }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "todo", before_id: "id-2", after_id: "id-3" },
  }]));
  expect(within(todo()).getAllByRole("link").map(link => link.textContent)).toEqual(["Task 2", "Task 1", "Task 3"]);
  expect(document.activeElement).toBe(moveButton(1));
});

test("moving into a hidden column from an empty source focuses the source heading", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1, "done"), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  await toggleColumn(t("statusDone"));
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await waitFor(() => expect(document.activeElement).toBe(within(todo()).getByRole("heading")));
  expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]);
});

test("a move into a hidden column focuses the previous card when there is no next card", async () => {
  mountIssues(<IssuesPage />, {
    issues: [issue(1), issue(2)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(2, "done"), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 2" });
  await toggleColumn(t("statusDone"));
  fireEvent.click((await moves(2)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await screen.findByText(t("issueMoved", { name: "ACM-2", status: t("statusDone") }));
  expect(document.activeElement).toBe(moveButton(1));
});

test("a move into a hidden column focuses the display button when the source disappears", async () => {
  const fields = { project_id: project.id };
  mountIssues(<IssueBoard projectId={project.id} />, {
    issues: [issue(1, "review", fields)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1, "done", fields), rebalanced: false }) : undefined,
  });
  const source = await screen.findByRole("region", { name: "Review" });
  expect(within(source).getByRole("link", { name: "Task 1" })).toBeTruthy();
  await toggleColumn(t("statusDone"));
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await screen.findByText(t("issueMoved", { name: "ACM-1", status: t("statusDone") }));
  expect(screen.queryByRole("region", { name: "Review" })).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole("button", { name: t("issueDisplayButton") }));
});

test("Escape closes a menu with no enabled items and keeps focus on its trigger", () => {
  render(<Menu label="Actions" items={[{ id: "disabled", label: "Unavailable", disabled: true, onSelect: () => {} }]} />);
  const trigger = screen.getByRole("button", { name: "Actions" });
  trigger.focus();
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  expect(screen.getByRole("menu")).toBeTruthy();
  expect(document.activeElement).toBe(trigger);
  fireEvent.keyDown(trigger, { key: "Escape" });
  expect(screen.queryByRole("menu")).toBeNull();
  expect(document.activeElement).toBe(trigger);
});

test("stationary mouse hit-test events do not hijack a keyboard-opened submenu", () => {
  render(<Menu label="Actions" items={[
    { id: "first", label: "Relations", submenu: [{ id: "rel-1", label: "Parent", onSelect: () => {} }] },
    { id: "second", label: "Move", submenu: [{ id: "move-1", label: "Move down", onSelect: () => {} }] },
  ]} />);
  fireEvent.click(screen.getByRole("button", { name: "Actions" }));
  const relations = screen.getByRole("menuitem", { name: "Relations" });
  const move = screen.getByRole("menuitem", { name: "Move" });
  move.focus();
  fireEvent.keyDown(move, { key: "ArrowRight" });
  expect(screen.getByRole("menu", { name: "Move" })).toBeTruthy();

  // Synthetic pointerenter (such as scroll/layout moving an item under a parked cursor) must not replace the submenu.
  fireEvent.pointerEnter(relations, { pointerType: "mouse", clientX: 50, clientY: 50 });
  expect(screen.getByRole("menu", { name: "Move" })).toBeTruthy();
  expect(screen.queryByRole("menu", { name: "Relations" })).toBeNull();

  // Real mouse movement over Relations opens its submenu, while duplicate coordinates do not steal focus back after keyboard navigation.
  fireEvent.pointerMove(relations, { pointerType: "mouse", clientX: 51, clientY: 50 });
  expect(screen.getByRole("menu", { name: "Relations" })).toBeTruthy();
  move.focus();
  fireEvent.keyDown(move, { key: "ArrowRight" });
  expect(screen.getByRole("menu", { name: "Move" })).toBeTruthy();
  fireEvent.pointerMove(relations, { pointerType: "mouse", clientX: 51, clientY: 50 });
  expect(screen.getByRole("menu", { name: "Move" })).toBeTruthy();
});

test("display keeps column toggles open, restores focus on Escape and dismisses on outside click", async () => {
  mountIssues(<IssuesPage />);
  await screen.findByRole("region", { name: t("statusDone") });
  const display = screen.getByRole("button", { name: t("issueDisplayButton") });
  fireEvent.click(display);
  const dialog = await screen.findByRole("dialog", { name: t("issueDisplayButton") });
  for (const name of [t("statusDone"), t("statusTodo")]) {
    const toggle = within(dialog).getByRole("button", { name, pressed: true });
    fireEvent.click(toggle);
    expect(within(dialog).getByRole("button", { name, pressed: false })).toBe(toggle);
    expect(screen.queryByRole("region", { name })).toBeNull();
  }
  fireEvent.keyDown(dialog, { key: "Escape" });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(document.activeElement).toBe(display);
  fireEvent.click(display);
  fireEvent.mouseDown(screen.getByRole("heading", { name: t("issues") }));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("menu supports arrow navigation, submenu keyboard navigation, Home, End, Escape, and outside click", async () => {
  mountIssues(<IssuesPage />, { issues: [issue(1), issue(2)] });
  await screen.findByRole("link", { name: "Task 1" });
  const menu = await openCardMenu(1);
  const first = menu.getByRole("menuitem", { name: t("issueActionRename") });
  const moveSub = menu.getByRole("menuitem", { name: t("issueActionMove") });
  const last = menu.getByRole("menuitem", { name: t("issueDelete") });
  expect(document.activeElement).toBe(first);
  fireEvent.keyDown(first, { key: "End" });
  expect(document.activeElement).toBe(last);
  fireEvent.keyDown(last, { key: "ArrowDown" });
  expect(document.activeElement).toBe(first);
  fireEvent.keyDown(first, { key: "ArrowUp" });
  expect(document.activeElement).toBe(last);
  fireEvent.keyDown(last, { key: "Home" });
  expect(document.activeElement).toBe(first);
  moveSub.focus();
  fireEvent.keyDown(moveSub, { key: "ArrowRight" });
  const submenu = await screen.findByRole("menu", { name: t("issueActionMove") });
  expect(document.activeElement).toBe(within(submenu).getByRole("menuitem", { name: t("moveDown", { name: "ACM-1" }) }));
  fireEvent.keyDown(submenu, { key: "ArrowLeft" });
  expect(screen.queryByRole("menu", { name: t("issueActionMove") })).toBeNull();
  expect(document.activeElement).toBe(moveSub);
  fireEvent.keyDown(moveSub, { key: "Escape" });
  expect(moveButton(1).getAttribute("aria-expanded")).toBe("false");
  expect(document.activeElement).toBe(moveButton(1));
  await openCardMenu(1);
  fireEvent.pointerDown(screen.getByRole("heading", { name: t("issues") }));
  expect(screen.queryByRole("menu")).toBeNull();
});

test("context menu supports rename, create subtask, pin toggle, and agent start confirmation", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo")],
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === "/api/issues/id-1" && method === "PATCH") {
        return Response.json(issue(1, "todo", { title: "Renamed task" }));
      }
      if (url.pathname === "/api/pins" && method === "POST") {
        return Response.json({ id: "pin-1", item_type: "issue", item_id: "id-1", title: "Renamed task", issue_number: 1, icon: "", position: 0 }, { status: 201 });
      }
    },
  });
  await screen.findByRole("link", { name: "Task 1" });

  // Rename issue through the context menu dialog.
  fireEvent.click((await openCardMenu(1)).getByRole("menuitem", { name: t("issueActionRename") }));
  const renameDialog = await screen.findByRole("dialog", { name: t("issueActionRename") });
  fireEvent.change(within(renameDialog).getByLabelText(t("issueTitle")), { target: { value: "Renamed task" } });
  fireEvent.click(within(renameDialog).getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes[0]).toEqual({
    path: "/api/issues/id-1",
    method: "PATCH",
    body: { title: "Renamed task", title_revision: 1 },
  }));

  // Pin to sidebar.
  fireEvent.click((await openCardMenu(1)).getByRole("menuitem", { name: t("issueActionPinToSidebar") }));
  await waitFor(() => expect(writes[1]).toEqual({
    path: "/api/pins",
    method: "POST",
    body: { item_type: "issue", item_id: "id-1" },
  }));

  // Assign an active agent routes through the start confirmation dialog.
  fireEvent.click((await openCardMenu(1)).getByRole("menuitem", { name: t("issueAssignee") }));
  fireEvent.click(await screen.findByRole("menuitemradio", { name: activeAgent.name }));
  const startConfirm = await screen.findByRole("dialog", { name: t("issueAssignStarts", { name: activeAgent.name }) });
  fireEvent.click(within(startConfirm).getByRole("button", { name: t("cancel") }));

  // Create subtask pre-fills parent identifier in CreateIssueDialog.
  fireEvent.click((await openCardMenu(1)).getByRole("menuitem", { name: t("issueActionCreateSubtask") }));
  const createDialog = await screen.findByRole("dialog", { name: t("issueNew") });
  expect(within(createDialog).getByText(t("issueCreateSubtaskOf", { identifier: "ACM-1" }))).toBeTruthy();
  fireEvent.click(within(createDialog).getByRole("button", { name: t("issueCreateMoreFields") }));
  expect((within(createDialog).getByLabelText(t("issueParent")) as HTMLInputElement).value).toBe("ACM-1");
});

test.each(["board", "list"])("a departed handler does not interrupt a move in %s view", async view => {
  const fields = { project_id: project.id };
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", fields)], handoff: "done",
    respond: (url, method) => membersWithoutHandler(url) ??
      (method === "POST" ? Response.json({ ...issue(1, "done", fields), rebalanced: false }) : undefined),
  });
  await screen.findByRole("link", { name: "Task 1" });
  if (view === "list") await switchLayout("issueListView");
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  expect(screen.queryByRole("dialog")).toBeNull();
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]));
});

test("a move before members load names the configured handler and submits once if the handler has departed", async () => {
  let finishMembers: (response: Response) => void = () => {};
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { project_id: project.id })], handoff: "done",
    respond: (url, method) => {
      if (url.pathname === "/api/members") return new Promise<Response>(resolve => { finishMembers = resolve; });
      if (method === "POST") return Response.json({ ...issue(1, "done", { project_id: project.id }), rebalanced: false });
    },
  });
  await screen.findByRole("link", { name: "Task 1" });
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText(t("issueHandoffMove", {
    member: t("issueConfiguredHandler"), status: t("statusDone"),
  }))).toBeTruthy();
  finishMembers(membersWithoutHandler(new URL("https://baton.test/api/members"))!);
  await within(await screen.findByRole("region", { name: t("statusDone") })).findByRole("link", { name: "Task 1" });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]);
});

test.each(["loading", "failed"])("an assignee has no name while members are %s", async state => {
  mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { assignee: { type: "member", id: "alice" } })],
    respond: url => url.pathname === "/api/members"
      ? state === "loading" ? new Promise<Response>(() => {}) : failure("request_failed", 500)
      : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  if (state === "failed") await screen.findByRole("button", { name: t("retry") });
  expect(within(todo()).getByText(t("issueMemberUnavailable"))).toBeTruthy();
  expect(within(todo()).queryByText(t("issueFormerMember"))).toBeNull();
});

test("a status missing from the cached Default workflow is discovered when it contains issues", async () => {
  const { reads } = mountIssues(<IssuesPage />, {
    defaultKeys: ["todo", "done", "cancelled"], issues: [issue(1, "review", { project_id: project.id })],
  });
  const group = await screen.findByRole("region", { name: t("issueOtherStatuses") });
  expect(within(group).getByRole("link", { name: "Task 1" })).toBeTruthy();
  expect(reads.filter(url => url.pathname === "/api/issues" && url.searchParams.get("status_key") === "review"))
    .toHaveLength(1);
});

test("workspace and fixed project boards retain separate search filters across navigation", async () => {
  function SwitchBoard() {
    const [fixed, setFixed] = useState(false);
    return <>
      <button type="button" onClick={() => setFixed(!fixed)}>Switch board</button>
      {fixed ? <IssueBoard projectId={project.id} /> : <IssuesPage />}
    </>;
  }
  mountIssues(<SwitchBoard />);
  const search = () => screen.getByLabelText(t("issueSearch"));
  await screen.findByRole("region", { name: "Review" });
  fill(t("issueSearch"), "Workspace draft");
  click("Switch board");
  await screen.findByRole("region", { name: t("statusTodo") });
  expect(columnNames()).toEqual([t("statusTodo"), t("statusDone")]);
  expect(search()).toHaveProperty("value", "");
  fill(t("issueSearch"), "Project draft");
  click("Switch board");
  expect(search()).toHaveProperty("value", "Workspace draft");
  click("Switch board");
  expect(search()).toHaveProperty("value", "Project draft");
});

test("board cards name active and archived agents and use a neutral fallback for unknown IDs", async () => {
  mountIssues(<IssuesPage />, {
    issues: [activeAgent.id, archivedAgent.id, "missing-agent"].map((id, index) =>
      issue(index + 1, "todo", { assignee: { type: "agent", id } })),
    respond: url => url.pathname === "/api/agents" ? Response.json({ agents: [activeAgent, archivedAgent] }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  const column = within(todo());
  expect(await column.findByText(activeAgent.name)).toBeTruthy();
  expect(column.getByText(t("agentArchivedName", { name: archivedAgent.name }))).toBeTruthy();
  expect(column.getByText(t("issueAgentUnavailable"))).toBeTruthy();
});

test.each([
  { projectId: undefined, view: "board" },
  { projectId: undefined, view: "list" },
  { projectId: project.id, view: "board" },
  { projectId: project.id, view: "list" },
])("filters $view by archived agent and carries the filter across pages (project: $projectId)", async ({ projectId, view }) => {
  const assignee = `agent:${archivedAgent.id}`;
  const fields = { project_id: project.id };
  const rows = [
    issue(1, "todo", { ...fields, assignee: { type: "agent", id: archivedAgent.id } }),
    issue(2, "todo", { ...fields, assignee: { type: "member", id: archivedAgent.id } }),
    issue(3, "todo", fields),
    issue(4, "todo", { ...fields, assignee: { type: "agent", id: archivedAgent.id } }),
    issue(5, "todo", { ...fields, assignee: { type: "agent", id: activeAgent.id } }),
  ];
  const { reads } = mountIssues(<IssueBoard projectId={projectId} />, {
    issues: rows,
    respond: url => {
      const params = url.searchParams;
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent, archivedAgent] });
      if (url.pathname !== "/api/issues" || params.get("assignee") !== assignee || params.get("status_key") !== "todo") return;
      const matches = rows.filter(row => `${row.assignee?.type}:${row.assignee?.id}` === assignee);
      return Response.json(params.has("cursor")
        ? { issues: matches.slice(1), next_cursor: null }
        : { issues: matches.slice(0, 1), next_cursor: "second" });
    },
  });
  await screen.findByRole("link", { name: "Task 3" });
  if (view === "list") await switchLayout("issueListView");
  const archived = t("agentArchivedName", { name: archivedAgent.name });
  await toggleFilter("issueFilterFacetAssignee", archived);
  const column = within(todo());
  fireEvent.click(await column.findByRole("button", { name: t("issueLoadMore") }));
  await column.findByRole("link", { name: "Task 4" });
  expect(column.getAllByRole("link").map(link => link.textContent)).toEqual(["Task 1", "Task 4"]);
  const requests = reads.filter(url => url.pathname === "/api/issues" &&
    url.searchParams.get("assignee") === assignee && url.searchParams.get("status_key") === "todo");
  expect(requests.map(url => url.searchParams.get("cursor"))).toEqual([null, "second"]);
  expect(requests.map(url => url.searchParams.get("project_id"))).toEqual([projectId ?? null, projectId ?? null]);
  expect(reads.some(url => url.pathname === "/api/agents" && url.searchParams.get("include_archived") === "true")).toBe(true);
});

test("cards show up to three label chips with an overflow count and the label filter narrows the board", async () => {
  const many = ["bug", "ui", "docs", "infra"].map(labelSummary);
  const { reads } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { labels: many }), issue(2, "todo", { labels: [labelSummary("ui")] }), issue(3, "todo")],
  });
  const card = (await screen.findByRole("link", { name: "Task 1" })).closest("li");
  if (!card) throw new Error("Issue card is missing");
  expect(Array.from(card.querySelectorAll("[data-label-chip]"), chip => chip.textContent)).toEqual(["Bug", "UI", "docs"]);
  expect(within(card).getByLabelText(t("labelMore", { count: 1 })).textContent).toBe("+1");

  await toggleFilter("issueFilterFacetLabel", "UI");
  await waitFor(() => expect(reads.some(url => url.searchParams.get("label_id") === "ui")).toBe(true));
  await waitFor(() => expect(within(todo()).queryByRole("link", { name: "Task 1" })).toBeTruthy());
  await waitFor(() => expect(within(todo()).queryByRole("link", { name: "Task 3" })).toBeNull());
  expect(within(todo()).getByRole("link", { name: "Task 2" })).toBeTruthy();
  click(t("issueClearFilters"));
  expect(await within(todo()).findByRole("link", { name: "Task 3" })).toBeTruthy();
});

test("list rows render label chips beside the title", async () => {
  mountIssues(<IssuesPage />, { issues: [issue(1, "todo", { labels: [labelSummary("bug")] })] });
  await screen.findByRole("link", { name: "Task 1" });
  await switchLayout("issueListView");
  const row = (await screen.findByRole("link", { name: "Task 1" })).closest("li");
  expect(row?.querySelector("[data-label-chip]")?.textContent).toBe("Bug");
});

test.each(["board", "list"])("waiting badge appears in the %s layout", async view => {
  mountIssues(<IssuesPage />, { issues: [issue(1, "todo", { waiting_count: 2, has_cancelled_blocker: true })] });
  await screen.findByRole("link", { name: "Task 1" });
  if (view === "list") await switchLayout("issueListView");
  expect(await screen.findByText(t("issueWaitingCount", { count: 2 }))).toBeTruthy();
});

const deliveryMoves = [
  { target: "done", label: "statusDone", action: "reviewApprove", state: "approved" },
  { target: "todo", label: "statusTodo", action: "reviewReturn", state: "returned" },
] as const;
const deliveryMoveCases = ["board", "sidebar"].flatMap(surface => deliveryMoves.map(move => ({ surface, ...move })));

test.each(deliveryMoveCases)("$surface confirms a pending delivery before moving toward $target", async ({ surface, target, label, action, state }) => {
  const row = issue(12, "in_review");
  const { writes } = mountIssues(surface === "board" ? <IssuesPage /> : <IssuePage issue={row.id} />, {
    issues: [row], defaultKeys: ["todo", "in_review", "done", "cancelled"],
    respond: (url, method) => {
      if (url.pathname === "/api/issues/id-12" && method === "GET") return Response.json({ ...row, attachments: [] });
      if (url.pathname === "/api/statuses") return Response.json({ statuses: [
        ["todo","unstarted"],["in_review","started"],["done","done"],["cancelled","closed"],
      ].map(([key,category],position) => ({ key, name:key, category,position,is_builtin:true,color:"#123456" })) });
      if (url.pathname === "/api/issues/id-12/reviews") return Response.json({ reviews: [{
        id:"round12", issue_id:row.id, workflow_id:"default", round_no:1, status_key:"in_review",
        state:"pending", automatic:true, reviewer_id:"bob", submitted_by_type:"agent", submitted_by_id:"worker",
        return_to_type:"agent", return_to_id:"worker", step_criteria:"", issue_criteria:"", delivery:"Finished",
        source_comment_id:null, comment_revision:null, source_run_id:null, next_status_key:"done", back_status_key:"todo",
        decision_by:null, decision_reason:"", submitted_at:row.created_at, decided_at:null, invalidated_at:null,
      }] });
      if (method === "POST") return Response.json({ ...row, status_key:target, attachments:[] });
    },
  });
  if (surface === "board") {
    await screen.findByRole("link", { name: "Task 12" });
    fireEvent.click((await moves(12)).getByRole("menuitem", { name: movedTo(t(label)) }));
  } else {
    const status = await screen.findByRole("button", { name: t("issueStatus") });
    await waitFor(() => expect(status.hasAttribute("disabled")).toBe(false));
    fireEvent.click(status);
    fireEvent.click(await screen.findByRole("menuitemradio", { name: t(label) }));
  }
  const dialog = within(await screen.findByRole("dialog",{name:t(action)}));
  expect(writes).toHaveLength(0);
  if (state === "returned") {
    expect(dialog.getByRole("button",{name:t(action)}).hasAttribute("disabled")).toBe(true);
    fireEvent.change(dialog.getByLabelText(t("reviewReason")),{target:{value:"Revise the report"}});
  }
  fireEvent.click(dialog.getByRole("button",{name:t(action)}));
  await waitFor(() => expect(writes).toEqual([{
    method:"POST",path:"/api/issues/id-12/reviews/round12/decision",
    body:state === "returned" ? {state,reason:"Revise the report",back_status_key:"todo"} : {state,reason:""},
  }]));
});

test.each([false, true])("board backlog exit uses one confirmation (member handoff: %s)", async handoff => {
  const fields = { assignee: { type: "agent", id: activeAgent.id }, ...(handoff && { project_id: project.id }) };
  const { writes } = mountIssues(handoff ? <IssueBoard projectId={project.id} /> : <IssuesPage />, {
    issues: [issue(1, "backlog", fields)],
    handoff: handoff ? "todo" : undefined,
    respond: (url, method) => {
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (method === "POST") return Response.json({ ...issue(1, "todo", fields), rebalanced: false });
    },
  });
  await screen.findByRole("link", { name: "Task 1" });
  fireEvent.click((await moves(1)).getByRole("menuitem", { name: movedTo(t("statusTodo")) }));
  const prompt = t(handoff ? "issueConfirmMove" : "issueBacklogStartTitle");
  const confirmation = await screen.findByRole("dialog", { name: prompt });
  expect(screen.getAllByRole("dialog")).toEqual([confirmation]);
  expect(writes).toEqual([]);
  fireEvent.click(within(confirmation).getByRole("button", { name: t(handoff ? "issueConfirmMove" : "issueBacklogDefer") }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST",
    body: { status_key: "todo", before_id: null, after_id: null, ...(handoff ? {} : { defer_start: true }) },
  }]));
  expect(screen.queryByRole("dialog")).toBeNull();
});
