import { AgentListSchema, IssueDetailSchema, type Status } from "@baton/core";
import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { IssuesPage } from "./issues-page";
import { issue, mountIssues, project } from "./issue-test-support";
import { SubIssues } from "./sub-issues";

test("a guest edits issues one at a time and is not offered deletion, dependencies or duplicates", async () => {
  mountIssues(<IssuesPage />, { role: "guest", issues: [issue(1, "todo", { project_id: project.id })] });
  const link = await screen.findByRole("link", { name: "Task 1" });
  expect(screen.queryByRole("checkbox", { name: t("batchSelectIssue", { identifier: "ACM-1" }) })).toBeNull();
  expect(screen.queryByRole("checkbox", { name: t("batchSelectAll") })).toBeNull();

  fireEvent.contextMenu(link);
  const menu = within(await screen.findByRole("menu", { name: t("issueContextMenu", { name: "ACM-1" }) }));
  expect(menu.getByRole("menuitem", { name: t("issueStatus") })).toBeTruthy();
  expect(menu.queryByRole("menuitem", { name: t("issueDelete") })).toBeNull();
  fireEvent.click(menu.getByRole("menuitem", { name: t("issueActionRelations") }));
  const relations = within(await screen.findByRole("menu", { name: t("issueActionRelations") }));
  expect(relations.getAllByRole("menuitem").map(item => item.textContent)).toEqual([t("issueSetParent")]);
});

test("a guest's sub-issues list children without batch edits, run activity or the subtask graph", async () => {
  const statuses: Status[] = [{ key: "todo", name: "Todo", category: "unstarted", position: 0, isBuiltin: true, color: "#94a3b8" }];
  const parent = IssueDetailSchema.parse({ ...issue(1, "todo", { project_id: project.id }), sub_issue_count: 2, attachments: [] });
  const children = [2, 3].map(number => ({ ...issue(number, "todo", { project_id: project.id }), parent_id: parent.id }));
  const { reads } = mountIssues(<SubIssues issue={parent} statuses={statuses} members={[]} />, {
    role: "guest",
    respond: url => url.pathname === `/api/issues/${parent.id}/children` ? Response.json({ issues: children }) : undefined,
  });
  expect(await screen.findByRole("link", { name: /ACM-2/u })).toBeTruthy();
  expect(screen.queryByRole("checkbox", { name: t("subIssueSelectAll") })).toBeNull();
  expect(screen.queryByRole("checkbox", { name: t("subIssueSelect", { identifier: "ACM-2" }) })).toBeNull();
  expect(screen.queryByRole("group", { name: t("subIssueViewMode") })).toBeNull();
  expect(reads.some(url => url.pathname === "/api/runs")).toBe(false);
});

test("a guest's recent assignees skip agents they picked as a member", async () => {
  const { setup, me, workspace } = await import("../test-support");
  const { AuthGuard } = await import("../shared/auth-guard");
  const { WorkspaceGuard } = await import("../platform/workspace-guard");
  const { RecentAssigneeChips } = await import("../shared/recent-assignee-chips");
  const { activeAgent } = await import("../test-support");
  const agent = AgentListSchema.parse({ agents: [activeAgent] }).agents[0]!;
  setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}>
      <RecentAssigneeChips
        recentPicks={[{ type: "agent", id: agent.id }, { type: "member", id: "alice" }]}
        selectedValue=""
        members={[{ userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "guest" }]}
        agents={[agent]}
        onSelect={() => undefined}
      />
    </WorkspaceGuard></AuthGuard>,
    { cachedMe: { ...me, workspaces: [{ ...workspace, role: "guest" }] } },
  );
  const chips = within(await screen.findByRole("group", { name: t("recentAssigneesLabel") }));
  expect(chips.getAllByRole("button").map(button => button.textContent)).toEqual(["Alice"]);
});
