import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { failure, library, mountSettings } from "../settings/settings-test-support";
import { click } from "../test-support";
import { issue, labelSummary, labels, project } from "./issue-test-support";
import { MyIssuesPage } from "./my-issues-page";

const alice = { type: "member", id: "alice" };
const bob = { type: "member", id: "bob" };

function mountMyIssues(rows: ReturnType<typeof issue>[]) {
  return mountSettings(<MyIssuesPage />, (path, method, body, search) => {
    if (path === "/api/issues" && method === "GET") {
      const assignee = search.get("assignee");
      const creator = search.get("creator");
      return Response.json({
        issues: rows.filter(row => (!assignee || (row.assignee && `member:${row.assignee.id}`) === assignee) &&
          (!creator || `${row.creator.type}:${row.creator.id}` === creator)),
        next_cursor: null,
      });
    }
    if (path === "/api/issues" && method === "POST") return Response.json({ ...issue(99), ...(body as object) }, { status: 201 });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/labels") return Response.json({ labels });
    if (path === "/api/workflows") return Response.json({ workflows: [] });
    if (path === "/api/members") return Response.json({ members: [{ user_id: "alice", name: "Alice", email: "a@example.test", role: "owner" }] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    return failure("not_found", 404);
  });
}

const tabs = () => screen.getByRole("group", { name: t("myIssuesTabs") });
const tab = (name: string) => within(tabs()).getByRole("button", { name: new RegExp(`^${name}`, "u") });
const list = (name: string) => screen.findByRole("list", { name: t("myIssuesList", { tab: name }) });

test("tabs switch between assigned, in-progress and created issues with server-side assignee and creator filters", async () => {
  const { fetch } = mountMyIssues([
    issue(1, "review", { title: "Review copy", assignee: alice, creator: bob, labels: [labelSummary("bug")], project_id: project.id, priority: "high" }),
    issue(2, "todo", { title: "Plan sprint", assignee: alice, creator: bob }),
    issue(3, "todo", { title: "Write brief", assignee: bob, creator: alice }),
  ]);
  expect(await screen.findByRole("heading", { level: 1, name: t("myIssues") })).toBeTruthy();
  const assigned = await list(t("myIssuesAssigned"));
  expect(within(assigned).getAllByRole("link").filter(link => link.getAttribute("href")?.includes("/issues/"))
    .map(link => link.textContent)).toEqual(["Review copy", "Plan sprint"]);
  const first = within(assigned).getByRole("link", { name: "Review copy" }).closest("li");
  if (!first) throw new Error("Issue row is missing");
  expect(first.querySelector("[data-label-chip]")?.textContent).toBe("Bug");
  expect(within(first).getByText("ACM-1")).toBeTruthy();
  expect(within(first).getByText("Review")).toBeTruthy();
  expect(within(first).getByText(t("issuePriorityHigh"))).toBeTruthy();
  expect(within(first).getByRole("link", { name: project.name }).getAttribute("href")).toBe("/acme-inc/projects/atlas");
  expect(tab(t("myIssuesAssigned")).getAttribute("aria-pressed")).toBe("true");

  const requested = fetch.mock.calls.map(([url]) => new URL(String(url))).filter(url => url.pathname === "/api/issues");
  expect(requested.map(url => Object.fromEntries(url.searchParams))).toEqual(expect.arrayContaining([
    { assignee: "member:alice", sort: "updated", order: "desc", limit: "100" },
    { creator: "member:alice", sort: "updated", order: "desc", limit: "100" },
  ]));

  fireEvent.click(tab(t("myIssuesInProgress")));
  const active = await list(t("myIssuesInProgress"));
  expect(within(active).getByRole("link", { name: "Review copy" })).toBeTruthy();
  expect(within(active).queryByRole("link", { name: "Plan sprint" })).toBeNull();

  fireEvent.click(tab(t("myIssuesCreated")));
  const created = await list(t("myIssuesCreated"));
  expect(within(created).getByRole("link", { name: "Write brief" })).toBeTruthy();
  expect(within(created).queryByRole("link", { name: "Review copy" })).toBeNull();
  expect(tab(t("myIssuesCreated")).getAttribute("aria-pressed")).toBe("true");
});

test("an empty tab explains itself and new issues are pre-assigned to the current member", async () => {
  const { writes } = mountMyIssues([issue(3, "todo", { title: "Write brief", assignee: bob, creator: alice })]);
  expect(await screen.findByText(t("myIssuesEmptyAssigned"))).toBeTruthy();
  fireEvent.click(tab(t("myIssuesInProgress")));
  expect(await screen.findByText(t("myIssuesEmptyInProgress"))).toBeTruthy();

  click(t("myIssuesCreateCta"));
  const dialog = await screen.findByRole("dialog", { name: t("issueNew") });
  await waitFor(() => expect(within(dialog).getByRole("button", { name: t("issueAssignee") }).textContent).toContain("Alice"));
  fireEvent.change(within(dialog).getByLabelText(t("issueTitle")), { target: { value: "Mine" } });
  click(t("issueCreate"));
  await waitFor(() => expect(writes).toEqual([{
    path: "/api/issues", method: "POST", body: { title: "Mine", assignee: { type: "member", id: "alice" } },
  }]));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

test("my issues shows the waiting count", async () => {
  mountMyIssues([issue(1, "todo", { assignee: alice, waiting_count: 1 })]);
  expect(await screen.findByText(t("issueWaitingCount", { count: 1 }))).toBeTruthy();
});

test("my issues flattens paginated pages and loads more issues on demand", async () => {
  const page1 = [issue(1, "todo", { title: "First page task", assignee: alice, creator: bob })];
  const page2 = [issue(2, "todo", { title: "Second page task", assignee: alice, creator: bob })];

  mountSettings(<MyIssuesPage />, (path, method, _body, search) => {
    if (path === "/api/issues" && method === "GET") {
      if (search.get("assignee") === "member:alice") {
        const cursor = search.get("cursor");
        return Response.json(
          cursor === "page-2"
            ? { issues: page2, next_cursor: null }
            : { issues: page1, next_cursor: "page-2" },
        );
      }
      return Response.json({ issues: [], next_cursor: null });
    }
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/labels") return Response.json({ labels });
    return failure("not_found", 404);
  });

  expect(await screen.findByRole("link", { name: "First page task" })).toBeTruthy();
  const loadMore = screen.getByRole("button", { name: t("issueLoadMore") });
  fireEvent.click(loadMore);
  expect(await screen.findByRole("link", { name: "Second page task" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "First page task" })).toBeTruthy();
  await waitFor(() => expect(screen.queryByRole("button", { name: t("issueLoadMore") })).toBeNull());
});

test("my issues supports right-click context menu on rows", async () => {
  const { writes } = mountSettings(<MyIssuesPage />, (path, method, body, search) => {
    if (path === "/api/issues" && method === "GET") {
      const assignee = search.get("assignee");
      const issues = assignee === "member:alice" ? [issue(1, "todo", { title: "Right-click me", assignee: alice, creator: bob })] : [];
      return Response.json({ issues, next_cursor: null });
    }
    if (path === "/api/issues/id-1" && method === "PATCH") return Response.json({ ...issue(1, "todo"), ...(body as object) });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/labels") return Response.json({ labels });
    if (path === "/api/workflows") return Response.json({ workflows: [] });
    if (path === "/api/members") return Response.json({ members: [{ user_id: "alice", name: "Alice", email: "a@example.test", role: "owner" }] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/quick-actions") return Response.json({ quick_actions: [] });
    if (path === "/api/issue-types") return Response.json({ issue_types: [] });
    return failure("not_found", 404);
  });

  const row = (await screen.findByRole("link", { name: "Right-click me" })).closest("li")!;
  fireEvent.contextMenu(row, { clientX: 120, clientY: 160 });
  const menu = await screen.findByRole("menu", { name: t("issueContextMenu", { name: "ACM-1" }) });
  fireEvent.click(within(menu).getByRole("menuitem", { name: t("issueActionRename") }));
  const renameDialog = await screen.findByRole("dialog", { name: t("issueActionRename") });
  fireEvent.change(within(renameDialog).getByLabelText(t("issueTitle")), { target: { value: "Renamed from My Issues" } });
  fireEvent.click(within(renameDialog).getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/issues/id-1",
    method: "PATCH",
    body: { title: "Renamed from My Issues", title_revision: 1 },
  }));
});
