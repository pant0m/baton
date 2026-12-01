import {
  AgentListSchema,
  IssueDetailSchema,
  SubtaskGraphSchema,
  type Status,
} from "@baton/core";
import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { activeAgent, workspace } from "../test-support";
import { mountIssues } from "./issue-test-support";
import { SubIssues } from "./sub-issues";
import { SubtaskDagSwimlane } from "./subtask-dag-swimlane";

const timestamp = "2026-12-01T08:00:00Z";

const statuses: Status[] = [
  { key: "todo", name: "Todo", category: "unstarted", position: 0, isBuiltin: true, color: "#94a3b8" },
  { key: "in_progress", name: "In Progress", category: "started", position: 1, isBuiltin: true, color: "#3b82f6" },
  { key: "done", name: "Done", category: "done", position: 2, isBuiltin: true, color: "#10b981" },
  { key: "cancelled", name: "Cancelled", category: "closed", position: 3, isBuiltin: true, color: "#64748b" },
];

const secondAgent = { ...activeAgent, id: "agent-qa", name: "QA Sentinel" };
const parsedAgents = AgentListSchema.parse({ agents: [activeAgent, secondAgent] }).agents;
const members = [
  { userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner" as const },
];

const rawGraph = {
  parent: {
    id: "parent-1",
    identifier: "ACM-100",
    title: "Release v0.8.0",
    status_key: "in_progress",
    assignee: { type: "squad", id: "squad-1" },
  },
  squad: {
    id: "squad-1",
    name: "Platform",
    mode: "leader_dispatch",
  },
  nodes: [
    {
      id: "sub-1",
      identifier: "ACM-101",
      title: "Migrate database schema",
      status_key: "done",
      status_category: "done",
      assignee: { type: "agent", id: activeAgent.id },
      dependency_start_held: false,
      latest_run: {
        id: "run-101",
        status: "completed",
        agent_id: activeAgent.id,
        runtime_id: "rt-1",
        route_index: 0,
        effective_model: "claude-sonnet-4-6",
        started_at: timestamp,
        finished_at: timestamp,
        verification_passed: 3,
        verification_total: 3,
        diff_additions: 48,
        diff_deletions: 4,
        diff_files: 2,
      },
    },
    {
      id: "sub-2",
      identifier: "ACM-102",
      title: "Implement failover API",
      status_key: "in_progress",
      status_category: "started",
      assignee: { type: "agent", id: secondAgent.id },
      dependency_start_held: false,
      latest_run: {
        id: "run-102",
        status: "running",
        agent_id: secondAgent.id,
        runtime_id: "rt-2",
        route_index: 2,
        effective_model: "gpt-5.4",
        started_at: timestamp,
        finished_at: null,
        verification_passed: 1,
        verification_total: 2,
        diff_additions: 120,
        diff_deletions: 15,
        diff_files: 4,
      },
    },
    {
      id: "sub-3",
      identifier: "ACM-103",
      title: "Run end-to-end verification",
      status_key: "todo",
      status_category: "unstarted",
      assignee: { type: "member", id: "alice" },
      dependency_start_held: true,
      latest_run: null,
    },
  ],
  edges: [
    { from_id: "sub-1", to_id: "sub-2", state: "satisfied" },
    { from_id: "sub-2", to_id: "sub-3", state: "waiting" },
  ],
};

test("SubtaskDagSwimlane renders stage columns, badges, Bezier edges, and interactive node detail bar", () => {
  const graph = SubtaskGraphSchema.parse(rawGraph);
  const { container } = mountIssues(
    <SubtaskDagSwimlane
      graph={graph}
      statuses={statuses}
      members={members}
      agents={parsedAgents}
      slug={workspace.slug}
    />,
  );

  const region = within(screen.getByRole("region", { name: t("dagSwimlaneLabel") }));
  expect(region.getByText(t("dagStageLabel", { stage: 1 }))).toBeTruthy();
  expect(region.getByText(t("dagStageLabel", { stage: 2 }))).toBeTruthy();
  expect(region.getByText(t("dagStageLabel", { stage: 3 }))).toBeTruthy();

  // Stage 2 running card displays pulsing indicator, verification badge, and failover route badge.
  const node2 = container.querySelector('[data-dag-node-id="sub-2"]') as HTMLElement;
  expect(node2).toBeTruthy();
  expect(node2.querySelector('[data-dag-running="true"]')).toBeTruthy();
  expect(within(node2).getByText(t("dagVerificationBadge", { passed: 1, total: 2 }))).toBeTruthy();
  expect(within(node2).getByText(t("dagFailoverBadge", { index: 2 }))).toBeTruthy();

  // Bezier edges carry exact dependency state attributes.
  expect(container.querySelector('[data-dag-edge="sub-1->sub-2"]')?.getAttribute("data-edge-state")).toBe("satisfied");
  expect(container.querySelector('[data-dag-edge="sub-2->sub-3"]')?.getAttribute("data-edge-state")).toBe("waiting");

  // Hint appears before selection; clicking node 2 populates the bottom detail bar.
  expect(region.getByText(t("dagSelectHint"))).toBeTruthy();
  fireEvent.click(node2);

  const detailBar = within(region.getByRole("region", { name: t("dagDetailBarLabel") }));
  expect(detailBar.getByText("Implement failover API")).toBeTruthy();
  expect(detailBar.getByText(t("dagDetailModel", { model: "gpt-5.4" }))).toBeTruthy();
  expect(detailBar.getByRole("link", { name: t("dagOpenSubIssue") }).getAttribute("href")).toBe("/acme-inc/issues/ACM-102");
  expect(detailBar.getByRole("link", { name: t("dagOpenLatestRun") }).getAttribute("href")).toBe("/acme-inc/runs/run-102");
  expect(detailBar.getByText("ACM-101")).toBeTruthy();
  expect(detailBar.getByText("ACM-103")).toBeTruthy();

  // Clicking the upstream dependency chip jumps selection to sub-1.
  fireEvent.click(detailBar.getByRole("button", { name: /ACM-101/u }));
  expect(detailBar.getByText("Migrate database schema")).toBeTruthy();
  expect(detailBar.getByRole("link", { name: t("dagOpenSubIssue") }).getAttribute("href")).toBe("/acme-inc/issues/ACM-101");
  expect(detailBar.getByRole("link", { name: t("dagOpenLatestRun") }).getAttribute("href")).toBe("/acme-inc/runs/run-101");
});

test("SubIssues toggles between list and DAG swimlane via SegmentedControl", async () => {
  const parentIssue = IssueDetailSchema.parse({
    id: "parent-1",
    number: 100,
    identifier: "ACM-100",
    title: "Release v0.8.0",
    description: "",
    status_key: "in_progress",
    priority: "high",
    assignee: null,
    creator: { type: "member", id: "alice" },
    project_id: null,
    parent_id: null,
    start_date: null,
    due_date: null,
    position: 0,
    revision: 1,
    created_at: timestamp,
    updated_at: timestamp,
    sub_issue_count: 3,
    sub_issue_done_count: 1,
    attachments: [],
  });

  const { reads } = mountIssues(
    <SubIssues
      issue={parentIssue}
      statuses={statuses}
      members={members}
      agents={parsedAgents}
    />,
    {
      respond: (url) => {
        if (url.pathname === "/api/issues/parent-1/children") {
          return Response.json({
            issues: [
              {
                id: "sub-1",
                number: 101,
                identifier: "ACM-101",
                title: "Migrate database schema",
                description: "",
                status_key: "done",
                priority: "none",
                assignee: { type: "agent", id: activeAgent.id },
                creator: { type: "member", id: "alice" },
                project_id: null,
                parent_id: "parent-1",
                start_date: null,
                due_date: null,
                position: 0,
                revision: 1,
                created_at: timestamp,
                updated_at: timestamp,
                sub_issue_count: 0,
                sub_issue_done_count: 0,
              },
            ],
          });
        }
        if (url.pathname === "/api/runs") {
          return Response.json({ runs: [], next_cursor: null });
        }
        if (url.pathname === "/api/issues/parent-1/subtask-graph") {
          return Response.json(rawGraph);
        }
      },
    },
  );

  // List view loads by default and does not request the subtask graph yet.
  expect(await screen.findByRole("link", { name: /ACM-101.*Migrate database schema/u })).toBeTruthy();
  expect(reads.some(url => url.pathname === "/api/issues/parent-1/subtask-graph")).toBe(false);

  // Switch to DAG swimlane view.
  const switcher = screen.getByRole("group", { name: t("subIssueViewMode") });
  fireEvent.click(within(switcher).getByRole("button", { name: t("subIssueViewDag") }));

  const dagRegion = within(await screen.findByRole("region", { name: t("dagSwimlaneLabel") }));
  expect(dagRegion.getByText(t("dagStageLabel", { stage: 1 }))).toBeTruthy();
  expect(dagRegion.getByText(t("dagStageLabel", { stage: 2 }))).toBeTruthy();
  expect(dagRegion.getByText("Implement failover API")).toBeTruthy();

  // Switch back to list view cleanly.
  fireEvent.click(within(switcher).getByRole("button", { name: t("subIssueViewList") }));
  expect(await screen.findByRole("link", { name: /ACM-101.*Migrate database schema/u })).toBeTruthy();
});
