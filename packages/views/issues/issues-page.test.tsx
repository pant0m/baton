import { createMemoryStorage } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
import { click, fill } from "../test-support";
import { IssueBoard, IssuesPage } from "./issues-page";
import { failure, issue, mountIssues, project } from "./issue-test-support";

const todo = () => screen.getByRole("region", { name: t("statusTodo") });
const done = () => screen.getByRole("region", { name: t("statusDone") });
const columnNames = () => screen.getAllByRole("region").filter(region => within(region).queryByRole("list"))
  .map(region => within(region).getByRole("heading").textContent);

function moves(number: number) {
  const link = screen.getByRole("link", { name: `Task ${number}` });
  const card = link.closest("li");
  if (!card) throw new Error("Expected an issue row");
  fireEvent.click(within(card).getByText(format(t("issueMove"), { name: `ACM-${number}` })));
  return within(card);
}

test("board columns follow Default workflow order and hide cancelled by default", async () => {
  mountIssues(<IssuesPage />, { issues: [issue(1, "todo", { priority: "unrecognized",
    assignee: { type: "member", id: "departed" }, sub_issue_count: 4, sub_issue_done_count: 2 })] });
  const link = await screen.findByRole("link", { name: "Task 1" });
  expect(link.getAttribute("href")).toBe("/acme-inc/issues/ACM-1");
  expect(columnNames()).toEqual([t("statusTodo"), "Review", t("statusDone")]);
  expect(within(todo()).getByText("ACM-1")).toBeTruthy();
  expect(within(todo()).getByText(t("projectUnknownPriority"))).toBeTruthy();
  expect(within(todo()).getByText(t("workflowFormerMember"))).toBeTruthy();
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
  expect(moves(2).queryByRole("button", { name: movedTo("Review") })).toBeNull();
  fireEvent.click(moves(1).getByRole("button", { name: movedTo(t("statusDone")) }));
  await waitFor(() => expect(writes).toHaveLength(1));
  await waitFor(() => expect(screen.queryByRole("region", { name: t("issueOtherStatuses") })).toBeNull());
});

test("move menu reorders using the displayed neighbours", async () => {
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1), issue(2), issue(3)],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(3), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 3" });
  fireEvent.click(moves(3).getByRole("button", { name: format(t("moveUp"), { name: "ACM-3" }) }));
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
  expect(menu.queryByRole("button", { name: movedTo("Review") })).toBeNull();
  expect(menu.getByRole("button", { name: format(t("moveDown"), { name: "ACM-1" }) }).hasAttribute("disabled")).toBe(false);
  if (pending) expect(menu.queryByRole("button", { name: movedTo(t("statusDone")) })).toBeNull();
  else expect(menu.getByRole("button", { name: movedTo(t("statusDone")) })).toBeTruthy();
  expect(writes).toEqual([]);
});

test("server refusal rolls back the optimistic move and announces the reason", async () => {
  let refuse: (response: Response) => void = () => {};
  const { writes } = mountIssues(<IssuesPage />, {
    issues: [issue(1)],
    respond: (_, method) => method === "POST" ? new Promise<Response>(resolve => { refuse = resolve; }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  fireEvent.click(moves(1).getByRole("button", { name: movedTo(t("statusDone")) }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(within(done()).getByRole("link", { name: "Task 1" })).toBeTruthy();
  refuse(failure("stale_neighbours"));
  const feedback = await screen.findByText(t("errorStaleNeighbours"));
  expect(feedback.closest("[aria-live=polite]")).toBeTruthy();
  expect(within(todo()).getByRole("link", { name: "Task 1" })).toBeTruthy();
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
  fireEvent.click(moves(1).getByRole("button", { name: movedTo(t("statusDone")) }));
  expect(within(await screen.findByRole("dialog")).getByText(format(t("issueHandoffMove"), {
    member: "Alice", status: t("statusDone"),
  }))).toBeTruthy();
  click(t("cancel"));
  expect(writes).toHaveLength(0);
  expect(within(todo()).getByRole("link", { name: "Task 1" })).toBeTruthy();
  fireEvent.click(moves(1).getByRole("button", { name: movedTo(t("statusDone")) }));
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
  const statusFilter = screen.getByText(t("issueStatusFilter"));
  fireEvent.click(statusFilter);
  fireEvent.click(within(statusFilter.parentElement!).getByRole("checkbox", { name: t("statusDone") }));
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
  const columnMenu = screen.getByText(t("issueColumns"));
  fireEvent.click(columnMenu);
  const columns = within(columnMenu.parentElement!);
  fireEvent.click(columns.getByRole("checkbox", { name: t("statusCancelled") }));
  expect(await screen.findByRole("region", { name: t("statusCancelled") })).toBeTruthy();
  fireEvent.click(columns.getByRole("checkbox", { name: t("statusDone") }));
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
    issues: [issue(1), issue(2, "done")],
    respond: (_, method) => method === "POST" ? Response.json({ ...issue(1, "done"), rebalanced: false }) : undefined,
  });
  await screen.findByRole("link", { name: "Task 1" });
  const statusFilter = screen.getByText(t("issueStatusFilter"));
  fireEvent.click(statusFilter);
  fireEvent.click(within(statusFilter.parentElement!).getByRole("checkbox", { name: t("statusTodo") }));
  expect(screen.queryByRole("region", { name: t("statusDone") })).toBeNull();
  fireEvent.click(moves(1).getByRole("button", { name: movedTo(t("statusDone")) }));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues/id-1/move", method: "POST", body: { status_key: "done", before_id: null, after_id: null },
  }]));
});
