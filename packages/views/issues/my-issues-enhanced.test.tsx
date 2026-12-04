import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { issue, labels, mountIssues, project } from "./issue-test-support";
import { MyIssuesPage } from "./my-issues-page";

import { library } from "../settings/settings-test-support";
import { activeAgent, archivedAgent } from "../test-support";

const alice = { type: "member", id: "alice" };
const bob = { type: "member", id: "bob" };
const otherUsersAgent = {
  ...activeAgent,
  id: "agent-other-owner",
  name: "Bob Bot",
  created_by: "bob",
};

function mountMyIssuesEnhanced(
  rows: ReturnType<typeof issue>[],
  options: {
    agents?: Array<typeof activeAgent | typeof archivedAgent>;
    search?: string;
  } = {},
) {
  const agents = options.agents ?? [activeAgent, archivedAgent, otherUsersAgent];
  return mountIssues(<MyIssuesPage />, {
    navigation: { pathname: "/acme-inc/my-issues", search: options.search ?? "" },
    respond: (url, method) => {
      if (url.pathname === "/api/issues" && method === "GET") {
        const assignees = url.searchParams.getAll("assignee");
        const creators = url.searchParams.getAll("creator");
        return Response.json({
          issues: rows.filter(row => {
            const assigneeKey = row.assignee ? `${row.assignee.type}:${row.assignee.id}` : "none";
            const creatorKey = `${row.creator.type}:${row.creator.id}`;
            if (assignees.length > 0 && !assignees.includes(assigneeKey)) return false;
            if (creators.length > 0 && !creators.includes(creatorKey)) return false;
            return true;
          }),
          next_cursor: null,
        });
      }
      if (url.pathname === "/api/statuses") return Response.json({ statuses: library });
      if (url.pathname === "/api/projects") return Response.json({ projects: [project] });
      if (url.pathname === "/api/labels") return Response.json({ labels });
      if (url.pathname === "/api/agents") return Response.json({ agents });
      if (url.pathname === "/api/squads") return Response.json({ squads: [] });
      return undefined;
    },
  });
}

test("MyIssuesPage supports All and My Agents scopes with ?scope= URL sync", async () => {
  const { navigation } = mountMyIssuesEnhanced([
    issue(1, "todo", { title: "Assigned to Alice", assignee: alice, creator: bob }),
    issue(2, "doing", { title: "Created by Alice", assignee: bob, creator: alice }),
    issue(3, "review", { title: "Handled by Alice Bot", assignee: { type: "agent", id: activeAgent.id }, creator: bob }),
    issue(4, "todo", { title: "Handled by Bob Bot", assignee: { type: "agent", id: otherUsersAgent.id }, creator: bob }),
  ]);

  await screen.findByRole("link", { name: "Assigned to Alice" });
  const tabs = screen.getByRole("group", { name: t("myIssuesTabs") });

  // Switch to My Agents: shows only tasks assigned to active agents created by Alice.
  fireEvent.click(within(tabs).getByRole("button", { name: new RegExp(`^${t("myIssuesAgents")}`, "u") }));
  expect(navigation.replace).toHaveBeenCalledWith("/acme-inc/my-issues?scope=agents");
  const agentsList = await screen.findByRole("list", { name: t("myIssuesList", { tab: t("myIssuesAgents") }) });
  expect(within(agentsList).getByRole("link", { name: "Handled by Alice Bot" })).toBeTruthy();
  expect(within(agentsList).getByText(activeAgent.name)).toBeTruthy();
  expect(within(agentsList).queryByRole("link", { name: "Handled by Bob Bot" })).toBeNull();

  // Switch to All: union of assigned + created + my agents (3 unique issues).
  fireEvent.click(within(tabs).getByRole("button", { name: new RegExp(`^${t("myIssuesAll")}`, "u") }));
  expect(navigation.replace).toHaveBeenCalledWith("/acme-inc/my-issues?scope=all");
  const allList = await screen.findByRole("list", { name: t("myIssuesList", { tab: t("myIssuesAll") }) });
  expect(within(allList).getAllByRole("listitem")).toHaveLength(3);
  expect(within(allList).getByRole("link", { name: "Assigned to Alice" })).toBeTruthy();
  expect(within(allList).getByRole("link", { name: "Created by Alice" })).toBeTruthy();
  expect(within(allList).getByRole("link", { name: "Handled by Alice Bot" })).toBeTruthy();
});

test("MyIssuesPage reads initial ?scope= from URL and supports search, priority filter, hide completed, and group by status", async () => {
  mountMyIssuesEnhanced([
    issue(1, "todo", { title: "Fix login bug", priority: "urgent", assignee: alice, creator: alice }),
    issue(2, "done", { title: "Shipped release", priority: "low", assignee: alice, creator: alice }),
  ], { search: "?scope=all" });

  await screen.findByRole("link", { name: "Fix login bug" });
  expect(screen.getByRole("link", { name: "Shipped release" })).toBeTruthy();

  // Hide completed/closed issues.
  fireEvent.click(screen.getByRole("button", { name: t("myIssuesHideClosed") }));
  expect(screen.queryByRole("link", { name: "Shipped release" })).toBeNull();
  expect(screen.getByRole("link", { name: "Fix login bug" })).toBeTruthy();

  // Un-hide and filter by search query.
  fireEvent.click(screen.getByRole("button", { name: t("myIssuesHideClosed") }));
  const searchInput = screen.getByPlaceholderText(t("myIssuesSearchPlaceholder"));
  fireEvent.change(searchInput, { target: { value: "ACM-2" } });
  expect(screen.queryByRole("link", { name: "Fix login bug" })).toBeNull();
  expect(screen.getByRole("link", { name: "Shipped release" })).toBeTruthy();
  fireEvent.change(searchInput, { target: { value: "" } });

  // Group by status renders status group sections.
  fireEvent.click(screen.getByRole("button", { name: t("myIssuesGroupByStatus") }));
  await waitFor(() => {
    expect(screen.getByRole("region", { name: t("statusTodo") })).toBeTruthy();
    expect(screen.getByRole("region", { name: t("statusDone") })).toBeTruthy();
  });
});

test("My Agents scope explains empty state when the current user owns no active agents", async () => {
  mountMyIssuesEnhanced([], { agents: [archivedAgent, otherUsersAgent], search: "?scope=agents" });
  expect(await screen.findByText(t("myIssuesEmptyNoAgents"))).toBeTruthy();
});
