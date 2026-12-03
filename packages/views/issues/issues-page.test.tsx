import { Menu } from "@baton/ui";
import { createMemoryStorage } from "@baton/core";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { activeAgent, archivedAgent, click, fill } from "../test-support";
import { IssuePage } from "./issue-page";
import { IssueBoard, IssuesPage } from "./issues-page";
import { failure, issue, labelSummary, membersWithoutHandler, mountIssues, project } from "./issue-test-support";

const todo = () => screen.getByRole("region", { name: t("statusTodo") });
const done = () => screen.getByRole("region", { name: t("statusDone") });
const columnNames = () => screen.getAllByRole("region").filter(region => within(region).queryByRole("list"))
  .map(region => within(region).getByRole("heading").textContent);

const moveButton = (number: number) => screen.getByRole("button", {
  name: t("issueMove", { name: `ACM-${number}` }),
});

function moves(number: number) {
  fireEvent.click(moveButton(number));
  return within(screen.getByRole("menu"));
}

function chooseToggle(label: string, name: string) {
  const trigger = screen.getByRole("button", { name: label });
  if (trigger.getAttribute("aria-expanded") === "false") fireEvent.click(trigger);
  fireEvent.click(screen.getByRole("menuitemcheckbox", { name }));
}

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
  expect(screen.queryByLabelText(t("projects"))).toBeNull();
  expect(moves(2).queryByRole("menuitem", { name: movedTo("Review") })).toBeNull();
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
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
  if (view === "list") click(t("issueListView"));
  fireEvent.click(moves(3).getByRole("menuitem", { name: t("moveUp", { name: "ACM-3" }) }));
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
  const menu = moves(1);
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
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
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
  await screen.findByRole("option", { name: "Alice" });
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  expect(within(await screen.findByRole("dialog")).getByText(t("issueHandoffMove", {
    member: "Alice", status: t("statusDone"),
  }))).toBeTruthy();
  click(t("cancel"));
  expect(writes).toHaveLength(0);
  expect(within(todo()).getByRole("link", { name: "Task 1" })).toBeTruthy();
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  click(t("issueConfirmMove"));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]));
});

test("filters combine in a debounced API query and clearing restores the full board", async () => {
  const { reads } = mountIssues(<IssuesPage />);
  await screen.findByRole("region", { name: t("statusDone") });
  await screen.findByRole("option", { name: "Atlas" });
  fill(t("projects"), project.id);
  fill(t("issueAssignee"), "none");
  fill(t("issuePriority"), "high");
  chooseToggle(t("issueStatusFilter"), t("statusDone"));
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

test("one compact toolbar holds the heading, labelled filters, column choice, view switch and new issue", async () => {
  mountIssues(<IssuesPage />);
  await screen.findByRole("region", { name: t("statusDone") });
  const toolbar = within(screen.getByRole("group", { name: t("issueToolbar") }));
  expect(toolbar.getByRole("heading", { name: t("issues") })).toBeTruthy();
  for (const label of ["issueSearch", "projects", "issueAssignee", "issuePriority"] as const) {
    const control = toolbar.getByLabelText(t(label), { exact: true });
    const labelElement = control.ownerDocument.querySelector(`label[for="${control.id}"]`);
    expect(labelElement?.classList.contains("sr-only")).toBe(true);
  }
  for (const name of [t("issueStatusFilter"), t("issueClearFilters"), t("issueColumns"),
    t("issueBoardView"), t("issueListView"), t("issueNew")]) expect(toolbar.getByRole("button", { name })).toBeTruthy();
});

test("view choice and shown or hidden columns persist, and the list follows workflow order", async () => {
  const storage = createMemoryStorage();
  const issues = [issue(3, "done"), issue(1), issue(2, "review")];
  const first = mountIssues(<IssuesPage />, { storage, issues });
  await screen.findByRole("link", { name: "Task 3" });
  chooseToggle(t("issueColumns"), t("statusCancelled"));
  expect(await screen.findByRole("region", { name: t("statusCancelled") })).toBeTruthy();
  chooseToggle(t("issueColumns"), t("statusDone"));
  click(t("issueListView"));
  first.unmount();
  mountIssues(<IssuesPage />, { storage, issues });
  await screen.findByRole("link", { name: "Task 2" });
  expect(columnNames()).toEqual([t("statusTodo"), "Review", t("statusCancelled")]);
  expect(screen.getByRole("button", { name: t("issueListView") }).getAttribute("aria-pressed")).toBe("true");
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
  if (view === "list") click(t("issueListView"));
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
  chooseToggle(t("issueStatusFilter"), t("statusTodo"));
  expect(screen.queryByRole("region", { name: t("statusDone") })).toBeNull();
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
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
  fireEvent.click(moves(1).getByRole("menuitem", { name: t("moveDown", { name: "ACM-1" }) }));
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
  chooseToggle(t("issueColumns"), t("statusDone"));
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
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
  chooseToggle(t("issueColumns"), t("statusDone"));
  fireEvent.click(moves(2).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await screen.findByText(t("issueMoved", { name: "ACM-2", status: t("statusDone") }));
  expect(document.activeElement).toBe(moveButton(1));
});

test("a move into a hidden column focuses the column menu when the source disappears", async () => {
  const fields = { project_id: project.id };
  mountIssues(<IssueBoard projectId={project.id} />, {
    issues: [issue(1, "review", fields)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1, "done", fields), rebalanced: false }) : undefined,
  });
  const source = await screen.findByRole("region", { name: "Review" });
  expect(within(source).getByRole("link", { name: "Task 1" })).toBeTruthy();
  chooseToggle(t("issueColumns"), t("statusDone"));
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await screen.findByText(t("issueMoved", { name: "ACM-1", status: t("statusDone") }));
  expect(screen.queryByRole("region", { name: "Review" })).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole("button", { name: t("issueColumns") }));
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

test("the column menu keeps checkboxes open across toggles and closes on Escape or outside click", async () => {
  mountIssues(<IssuesPage />);
  const columns = await screen.findByRole("button", { name: t("issueColumns") });
  click(t("issueColumns"));
  const menu = within(screen.getByRole("menu"));
  const doneItem = menu.getByRole("menuitemcheckbox", { name: t("statusDone"), checked: true });
  fireEvent.click(doneItem);
  expect(screen.getByRole("menuitemcheckbox", { name: t("statusDone"), checked: false })).toBe(doneItem);
  fireEvent.click(menu.getByRole("menuitemcheckbox", { name: t("statusTodo"), checked: true }));
  expect(menu.getByRole("menuitemcheckbox", { name: t("statusTodo"), checked: false })).toBeTruthy();
  fireEvent.keyDown(doneItem, { key: "Escape" });
  expect(screen.queryByRole("menu")).toBeNull();
  expect(document.activeElement).toBe(columns);
  click(t("issueColumns"));
  fireEvent.pointerDown(screen.getByRole("heading", { name: t("issues") }));
  expect(screen.queryByRole("menu")).toBeNull();
});

test("menu supports arrow navigation, Home, End, Escape, and outside click", async () => {
  mountIssues(<IssuesPage />, { issues: [issue(1), issue(2)] });
  await screen.findByRole("link", { name: "Task 1" });
  const menu = moves(1);
  const down = menu.getByRole("menuitem", { name: t("moveDown", { name: "ACM-1" }) });
  const last = menu.getByRole("menuitem", { name: movedTo(t("statusCancelled")) });
  expect(document.activeElement).toBe(down);
  fireEvent.keyDown(down, { key: "End" });
  expect(document.activeElement).toBe(last);
  fireEvent.keyDown(last, { key: "ArrowDown" });
  expect(document.activeElement).toBe(down);
  fireEvent.keyDown(down, { key: "ArrowUp" });
  expect(document.activeElement).toBe(last);
  fireEvent.keyDown(last, { key: "Home" });
  expect(document.activeElement).toBe(down);
  fireEvent.keyDown(down, { key: "Escape" });
  expect(moveButton(1).getAttribute("aria-expanded")).toBe("false");
  expect(document.activeElement).toBe(moveButton(1));
  moves(1);
  fireEvent.pointerDown(screen.getByRole("heading", { name: t("issues") }));
  expect(screen.queryByRole("menu")).toBeNull();
});

test.each(["board", "list"])("a departed handler does not interrupt a move in %s view", async view => {
  const fields = { project_id: project.id };
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", fields)], handoff: "done",
    respond: (url, method) => membersWithoutHandler(url) ??
      (method === "POST" ? Response.json({ ...issue(1, "done", fields), rebalanced: false }) : undefined),
  });
  await screen.findByRole("option", { name: "Bob" });
  await screen.findByRole("link", { name: "Task 1" });
  if (view === "list") click(t("issueListView"));
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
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
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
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
  if (view === "list") click(t("issueListView"));
  const archived = t("agentArchivedName", { name: archivedAgent.name });
  const select = within(screen.getByLabelText(t("issueAssignee")));
  expect(await select.findByRole("option", { name: archived })).toHaveProperty("value", assignee);
  fill(t("issueAssignee"), assignee);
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

  await screen.findByRole("option", { name: "Bug" });
  expect((screen.getByLabelText(t("labelFilter")) as HTMLSelectElement).value).toBe("");
  fill(t("labelFilter"), "ui");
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
  click(t("issueListView"));
  const row = (await screen.findByRole("link", { name: "Task 1" })).closest("li");
  expect(row?.querySelector("[data-label-chip]")?.textContent).toBe("Bug");
});

test.each(["board", "list"])("waiting badge appears in the %s layout", async view => {
  mountIssues(<IssuesPage />, { issues: [issue(1, "todo", { waiting_count: 2, has_cancelled_blocker: true })] });
  await screen.findByRole("link", { name: "Task 1" });
  if (view === "list") fireEvent.click(screen.getByRole("button", { name: t("issueListView") }));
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
    fireEvent.click(moves(12).getByRole("menuitem", { name: movedTo(t(label)) }));
  } else {
    const status = await screen.findByLabelText(t("issueStatus"));
    await waitFor(() => expect(status.hasAttribute("disabled")).toBe(false));
    fireEvent.change(status, { target: { value: target } });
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
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusTodo")) }));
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
