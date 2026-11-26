import { createMemoryStorage } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
import { click, fill } from "../test-support";
import { IssueBoard, IssuesPage } from "./issues-page";
import { failure, issue, membersWithoutHandler, mountIssues, project } from "./issue-test-support";

const todo = () => screen.getByRole("region", { name: t("statusTodo") });
const done = () => screen.getByRole("region", { name: t("statusDone") });
const columnNames = () => screen.getAllByRole("region").filter(region => within(region).queryByRole("list"))
  .map(region => within(region).getByRole("heading").textContent);

const moveButton = (number: number) => screen.getByRole("button", {
  name: format(t("issueMove"), { name: `ACM-${number}` }),
});

function moves(number: number) {
  fireEvent.click(moveButton(number));
  return within(screen.getByRole("menu"));
}

function chooseToggle(label: string, name: string) {
  fireEvent.click(screen.getByRole("button", { name: label }));
  fireEvent.click(screen.getByRole("menuitemcheckbox", { name }));
}

test("board columns follow Default workflow order and hide cancelled by default", async () => {
  mountIssues(<IssuesPage />, { issues: [issue(1, "todo", { priority: "unrecognized",
    assignee: { type: "member", id: "departed" }, sub_issue_count: 4, sub_issue_done_count: 2 })] });
  const link = await screen.findByRole("link", { name: "Task 1" });
  expect(link.getAttribute("href")).toBe("/acme-inc/issues/ACM-1");
  expect(columnNames()).toEqual([t("statusTodo"), "Review", t("statusDone")]);
  expect(within(todo()).getByText("ACM-1")).toBeTruthy();
  expect(within(todo()).getByText(t("projectUnknownPriority"))).toBeTruthy();
  expect(await within(todo()).findByText(t("workflowFormerMember"))).toBeTruthy();
  expect(within(todo()).getByText("2/4")).toBeTruthy();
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
  await waitFor(() => expect(writes).toHaveLength(1));
  await waitFor(() => expect(screen.queryByRole("region", { name: t("issueOtherStatuses") })).toBeNull());
});

test("move menu reorders using the displayed neighbours", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1), issue(2), issue(3)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(3), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 3" });
  fireEvent.click(moves(3).getByRole("menuitem", { name: format(t("moveUp"), { name: "ACM-3" }) }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-3/move", method: "POST", body: { status_key: "todo", before_id: "id-1", after_id: "id-2" },
  }]));
  expect(within(todo()).getAllByRole("link").map(link => link.textContent)).toEqual(["Task 1", "Task 3", "Task 2"]);
});

function movedTo(status: string) {
  return format(t("issueMoveToTop"), { status });
}

test.each([false, true])("cross-status moves are refused for the card's own workflow (project pending: %s)", async (pending) => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { project_id: project.id }), issue(2)],
    respond: url => pending && url.pathname === "/api/projects" ? new Promise<Response>(() => {}) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  const menu = moves(1);
  expect(menu.queryByRole("menuitem", { name: movedTo("Review") })).toBeNull();
  expect(menu.getByRole("menuitem", { name: format(t("moveDown"), { name: "ACM-1" }) }).hasAttribute("disabled")).toBe(false);
  if (pending) expect(menu.queryByRole("menuitem", { name: movedTo(t("statusDone")) })).toBeNull();
  else expect(menu.getByRole("menuitem", { name: movedTo(t("statusDone")) })).toBeTruthy();
  expect(writes).toEqual([]);
});

test.each([false, true])("refusal rolls back and announces the reason (user moved focus: %s)", async movedFocus => {
  let refuse: (response: Response) => void = () => {};
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1)],
    respond: (_, method) => method === "POST" ? new Promise<Response>(resolve => { refuse = resolve; }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  await waitFor(() => expect(writes).toHaveLength(1));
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
  expect(within(await screen.findByRole("dialog")).getByText(format(t("issueHandoffMove"), {
    member: "Alice", status: t("statusDone"),
  }))).toBeTruthy();
  click(t("cancel"));
  expect(writes).toHaveLength(0);
  expect(within(todo()).getByRole("link", { name: "Task 1" })).toBeTruthy();
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  click(t("issueConfirmMove"));
  await waitFor(() => expect(writes).toHaveLength(1));
});

test("filters combine in a debounced API query and clearing restores the full board", async () => {
  const { reads } = mountIssues(<IssuesPage />);
  await screen.findByRole("region", { name: t("statusDone") });
  await screen.findByRole("option", { name: "Atlas" });
  fill(t("projects"), project.id);
  fill(t("projectLead"), "none");
  fill(t("projectPriority"), "high");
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
  expect(screen.queryByRole("button", { name: format(t("issueDrag"), { name: "ACM-1" }) })).toBeNull();
});

test("paging uses the next cursor, and a failing column retries independently", async () => {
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
  const message = await screen.findByText(format(t("issueMoved"), { name: "ACM-1", status: t("statusDone") }));
  expect(message.closest("[aria-live=polite]")).toBeTruthy();
  expect(document.activeElement).toBe(moveButton(3));
});

test("move down restores focus to the reordered card", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1), issue(2), issue(3)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 3" });
  fireEvent.click(moves(1).getByRole("menuitem", { name: format(t("moveDown"), { name: "ACM-1" }) }));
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

test("menu supports arrow navigation, Home, End, Escape, and outside click", async () => {
  mountIssues(<IssuesPage />, { issues: [issue(1), issue(2)] });
  await screen.findByRole("link", { name: "Task 1" });
  const menu = moves(1);
  const down = menu.getByRole("menuitem", { name: format(t("moveDown"), { name: "ACM-1" }) });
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

test("a move before members load names the configured handler and closes if the handler has departed", async () => {
  let finishMembers: (response: Response) => void = () => {};
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { project_id: project.id })], handoff: "done",
    respond: url => url.pathname === "/api/members"
      ? new Promise<Response>(resolve => { finishMembers = resolve; }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  fireEvent.click(moves(1).getByRole("menuitem", { name: movedTo(t("statusDone")) }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText(format(t("issueHandoffMove"), {
    member: t("issueConfiguredHandler"), status: t("statusDone"),
  }))).toBeTruthy();
  finishMembers(membersWithoutHandler(new URL("https://baton.test/api/members"))!);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([]);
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
  expect(within(todo()).queryByText(t("workflowFormerMember"))).toBeNull();
});
