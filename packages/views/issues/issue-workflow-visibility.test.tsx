import { IssueDetailSchema, StatusListSchema, type IssueDetail, type Status } from "@baton/core";
import { screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { IssueWorkflowProgress } from "./issue-workflow-progress";
import { failure, mountIssues } from "./issue-test-support";

const timestamp = "2026-11-27T00:00:00Z";
const alice = { type: "member" as const, id: "alice" };

const wireStatuses = [
  { key: "todo", name: "Todo", category: "unstarted", position: 0, is_builtin: true, color: "#667484" },
  { key: "in_progress", name: "In Progress", category: "started", position: 1, is_builtin: true, color: "#3077A7" },
  { key: "in_review", name: "In Review", category: "started", position: 2, is_builtin: true, color: "#8154A8" },
  { key: "done", name: "Done", category: "done", position: 3, is_builtin: true, color: "#2D8059" },
  { key: "cancelled", name: "Cancelled", category: "closed", position: 4, is_builtin: true, color: "#986554" },
];
const parsedStatuses: readonly Status[] = StatusListSchema.parse({ statuses: wireStatuses }).statuses;

function makeStep(status_key: string, position: number, handler: { type: string; id: string | null } = { type: "none", id: null }) {
  return {
    status_key, position, handler, instructions: "",
    next_status_key: null, back_status_key: null, effective_next_status_key: null,
  };
}

const defaultWorkflow = {
  id: "wf-default", name: "Default", description: "", is_default: true,
  created_by: null, created_at: timestamp, updated_at: timestamp,
  steps: [
    makeStep("todo", 0),
    makeStep("in_progress", 1),
    makeStep("done", 2),
    makeStep("cancelled", 3),
  ],
};

const customWorkflow = {
  id: "wf-delivery", name: "研发交付", description: "", is_default: false,
  created_by: null, created_at: timestamp, updated_at: timestamp,
  steps: [
    // Intentionally out of position order to verify position sorting.
    makeStep("done", 3),
    makeStep("todo", 0),
    makeStep("in_review", 2, { type: "agent", id: "agent-1" }),
    makeStep("cancelled", 4),
    makeStep("in_progress", 1, alice),
  ],
};

const customProject = {
  id: "proj-atlas", name: "Atlas", icon: "A", description: "", status: "in_progress", priority: "none",
  start_date: null, target_date: null, lead: null, creator: alice, workflow_id: customWorkflow.id,
  created_at: timestamp, updated_at: timestamp, progress: { done: 0, total: 0, cancelled: 0, percent: 0 },
};

const defaultProject = {
  ...customProject, id: "proj-default", name: "Horizon", workflow_id: defaultWorkflow.id,
};

function makeIssue(overrides: Partial<{ status_key: string; project_id: string | null }> = {}): IssueDetail {
  return IssueDetailSchema.parse({
    id: "issue-1", number: 1, identifier: "ACM-1", title: "Visibility task", description: "",
    status_key: overrides.status_key ?? "in_progress", priority: "none", assignee: null, creator: alice,
    project_id: overrides.project_id === undefined ? customProject.id : overrides.project_id,
    parent_id: null, start_date: null, due_date: null, position: 0, revision: 1,
    created_at: timestamp, updated_at: timestamp, sub_issue_count: 0, sub_issue_done_count: 0, attachments: [],
  });
}

function renderProgress(issue: IssueDetail, respond?: (url: URL, method: string, body: unknown) => Response | undefined) {
  return mountIssues(
    <IssueWorkflowProgress issue={issue} statuses={parsedStatuses} />,
    {
      respond: (url, method, body) => {
        const overridden = respond?.(url, method, body);
        if (overridden) return overridden;
        if (url.pathname === "/api/workflows") return Response.json({ workflows: [defaultWorkflow, customWorkflow] });
        if (url.pathname === `/api/projects/${customProject.id}`) return Response.json(customProject);
        if (url.pathname === `/api/projects/${defaultProject.id}`) return Response.json(defaultProject);

      },
    },
  );
}

test("IssueWorkflowProgress shows inherited project workflow, sorted stage strip, current highlight, and handoff badges", async () => {
  renderProgress(makeIssue({ status_key: "in_progress", project_id: customProject.id }));

  const workflowLink = await screen.findByRole("link", { name: "研发交付" });
  expect(workflowLink.getAttribute("href")).toBe("/acme-inc/settings/workflows/wf-delivery");
  expect(screen.getByText(t("workflowActiveLabel"))).toBeTruthy();
  expect(screen.getByText(t("workflowSourceProject", { project: "Atlas" }))).toBeTruthy();
  expect(screen.queryByText(t("workflowSourceDefault"))).toBeNull();

  const strip = screen.getByRole("list", { name: t("workflowStageProgress") });
  const items = within(strip).getAllByRole("listitem");
  // Non-cancelled stages sorted by position: todo, in_progress, in_review, done (cancelled omitted).
  expect(items).toHaveLength(4);
  expect(items[0]?.textContent).toContain(t("statusTodo"));
  expect(items[1]?.textContent).toContain(t("statusInProgress"));
  expect(items[2]?.textContent).toContain(t("statusInReview"));
  expect(items[3]?.textContent).toContain(t("statusDone"));
  expect(within(strip).queryByText(t("statusCancelled"))).toBeNull();

  // Current step highlight via aria-current="step".
  expect(items[0]?.getAttribute("aria-current")).toBeNull();
  expect(items[1]?.getAttribute("aria-current")).toBe("step");
  expect(items[2]?.getAttribute("aria-current")).toBeNull();
  expect(items[3]?.getAttribute("aria-current")).toBeNull();

  // Handoff indicators only on steps with handler.type !== "none".
  expect(within(items[0]!).queryByText(t("workflowHandoffMarker"))).toBeNull();
  const inProgressHandoff = within(items[1]!).getByText(t("workflowHandoffMarker"));
  expect(inProgressHandoff.getAttribute("title")).toBe(t("workflowStepHandoffTitle"));
  const inReviewHandoff = within(items[2]!).getByText(t("workflowHandoffMarker"));
  expect(inReviewHandoff.getAttribute("title")).toBe(t("workflowStepHandoffTitle"));
  expect(within(items[3]!).queryByText(t("workflowHandoffMarker"))).toBeNull();
});

test("IssueWorkflowProgress shows the source of the default workflow for issues with and without a project", async () => {
  const noProject = renderProgress(makeIssue({ status_key: "todo", project_id: null }));
  const link = await screen.findByRole("link", { name: defaultWorkflow.name });
  expect(link.getAttribute("href")).toBe("/acme-inc/settings/workflows/wf-default");
  expect(screen.getByText(t("workflowSourceDefault"))).toBeTruthy();
  const strip = screen.getByRole("list", { name: t("workflowStageProgress") });
  const items = within(strip).getAllByRole("listitem");
  expect(items).toHaveLength(3);
  expect(items[0]?.getAttribute("aria-current")).toBe("step");
  noProject.unmount();

  renderProgress(makeIssue({ status_key: "done", project_id: defaultProject.id }));
  const projectDefaultLink = await screen.findByRole("link", { name: defaultWorkflow.name });
  expect(projectDefaultLink.getAttribute("href")).toBe("/acme-inc/settings/workflows/wf-default");
  expect(screen.getByText(t("workflowSourceProject", { project: "Horizon" }))).toBeTruthy();
  expect(screen.queryByText(t("workflowSourceDefault"))).toBeNull();
  const defaultStrip = screen.getByRole("list", { name: t("workflowStageProgress") });
  expect(within(defaultStrip).getAllByRole("listitem")[2]?.getAttribute("aria-current")).toBe("step");
});

test("IssueWorkflowProgress includes and highlights the cancelled step when the issue is cancelled", async () => {
  renderProgress(makeIssue({ status_key: "cancelled", project_id: customProject.id }));
  const strip = await screen.findByRole("list", { name: t("workflowStageProgress") });
  const items = within(strip).getAllByRole("listitem");
  expect(items).toHaveLength(5);
  expect(items[4]?.textContent).toContain(t("statusCancelled"));
  expect(items[4]?.getAttribute("aria-current")).toBe("step");
});

test("IssueWorkflowProgress does not falsely display the default workflow when a project fails to load", async () => {
  const { client } = renderProgress(makeIssue({ status_key: "todo", project_id: customProject.id }), url =>
    url.pathname === `/api/projects/${customProject.id}` ? failure("not_found", 404) : undefined);
  await waitFor(() => expect(client.getQueryCache().getAll().some(query => query.state.status === "error")).toBe(true));
  expect(screen.queryByText(t("workflowActiveLabel"))).toBeNull();
  expect(screen.queryByRole("link", { name: defaultWorkflow.name })).toBeNull();
});
