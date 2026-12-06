import { createApiClient, createMemoryStorage, ProjectSchema, type IssueViewFilters } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { ProjectInsightsPanel } from "../projects/project-insights-panel";
import { mountProject, project as sampleProject } from "../projects/project-test-support";
import { AuthGuard } from "../shared/auth-guard";
import { IssueViewProvider, useOptionalIssueView } from "../shared/issue-view-provider";
import { me, setup, workspace } from "../test-support";
import { IssueFilters } from "./issue-filters";
import { IssuePage } from "./issue-page";
import { issue, toggleFilter } from "./issue-test-support";

test("issue page shows the self-completed badge only when self_completed is true", async () => {
  let selfCompleted = true;
  const fetch = vi.fn<typeof globalThis.fetch>(async input => {
    const url = new URL(String(input));
    if (url.pathname === "/api/issues/ACM-1") {
      return Response.json({
        ...issue(1, "done", { title: "Autonomous fix", self_completed: selfCompleted }),
        attachments: [],
        reactions: [],
        duplicates: [],
        done_checks: [],
      });
    }
    if (url.pathname === "/api/statuses") return Response.json({ statuses: [{ key: "done", name: "Done", category: "done", position: 0, is_builtin: true, color: "#10b981" }] });
    if (url.pathname === "/api/members") return Response.json({ members: [] });
    if (url.pathname === "/api/projects") return Response.json({ projects: [], next_cursor: null });
    if (url.pathname === "/api/agents") return Response.json({ agents: [] });
    if (url.pathname === "/api/squads") return Response.json({ squads: [] });
    if (url.pathname === "/api/labels") return Response.json({ labels: [] });
    if (url.pathname === "/api/issue-types") return Response.json({ issue_types: [] });
    if (url.pathname === "/api/issue-properties") return Response.json({ properties: [] });
    if (url.pathname.endsWith("/comments")) return Response.json({ comments: [] });
    if (url.pathname.endsWith("/activities")) return Response.json({ activities: [], next_cursor: null });
    if (url.pathname.endsWith("/reviews")) return Response.json({ reviews: [] });
    if (url.pathname.endsWith("/runs")) return Response.json({ runs: [], next_cursor: null });
    if (url.pathname.endsWith("/dependencies")) return Response.json({ waiting_on: [], blocking: [], start_held: false });
    if (url.pathname.endsWith("/pull-requests")) return Response.json({ pull_requests: [] });
    if (url.pathname.endsWith("/deliverables")) return Response.json({ deliverables: [] });
    if (url.pathname.endsWith("/peer-asks")) return Response.json({ peer_asks: [] });
    if (url.pathname.endsWith("/summons")) return Response.json({ summons: [] });
    if (url.pathname.endsWith("/wakeups")) return Response.json({ wakeups: [] });
    if (url.pathname.endsWith("/pins")) return Response.json({ pins: [] });
    return Response.json({});
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const { client } = setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <IssueViewProvider storage={createMemoryStorage()}>
          <IssuePage issue="ACM-1" apiBase="https://baton.test" />
        </IssueViewProvider>
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  expect(await screen.findByText("Autonomous fix")).toBeTruthy();
  expect(screen.getAllByText(t("issueSelfCompletedBadge")).length).toBeGreaterThan(0);

  selfCompleted = false;
  await client.invalidateQueries();
  await waitFor(() => expect(screen.queryByText(t("issueSelfCompletedBadge"))).toBeNull());
});

test("issue filters expose the self-completed facet, active pill, and advanced rule option", async () => {
  function Harness() {
    const [filters, setFilters] = useState<IssueViewFilters>({});
    return (
      <div>
        <IssueFilters
          filters={filters}
          projects={[]}
          members={[]}
          agents={[]}
          squads={[]}
          labels={[]}
          issueTypes={[]}
          statusKeys={["todo", "done"]}
          statusName={k => k}
          onChange={setFilters}
        />
        <output data-testid="serialized">{JSON.stringify(filters)}</output>
      </div>
    );
  }
  const api = createApiClient({ baseUrl: "https://baton.test", fetch: vi.fn(async () => Response.json({})), getWorkspaceId: () => workspace.id });
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <Harness />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  await toggleFilter("issueFilterFacetSelfCompleted", t("issueSelfCompletedOnly"));
  expect(screen.getByTestId("serialized").textContent).toBe(JSON.stringify({ selfCompleted: true }));
  const removeBtn = screen.getByRole("button", { name: t("issueFilterPillRemove", { label: t("issueSelfCompletedOnly") }) });
  fireEvent.click(removeBtn);
  expect(screen.getByTestId("serialized").textContent).toBe("{}");
});

test("project insights shows self-completed count and filters tasks on click", async () => {
  const onFilterTasks = vi.fn();
  function FilterProbe() {
    const view = useOptionalIssueView(workspace.id);
    return <output data-testid="project-filter">{JSON.stringify(view?.filters.projects[sampleProject.id] ?? {})}</output>;
  }
  mountProject(
    <IssueViewProvider storage={createMemoryStorage()}>
      <ProjectInsightsPanel
        project={ProjectSchema.parse({ ...sampleProject, progress: { done: 2, total: 3, cancelled: 0, percent: 67 } })}
        deleting={false}
        showRecentActivity={false}
        onFilterTasks={onFilterTasks}
        onViewAllActivity={() => {}}
      />
      <FilterProbe />
    </IssueViewProvider>,
    path => {
      if (path.startsWith("/api/issues")) {
        return Response.json({
          issues: [
            issue(1, "done", { project_id: sampleProject.id, self_completed: true }),
            issue(2, "done", { project_id: sampleProject.id, self_completed: false }),
            issue(3, "todo", { project_id: sampleProject.id, self_completed: false }),
          ],
          next_cursor: null,
        });
      }
      if (path === "/api/statuses") {
        return Response.json({
          statuses: [
            { key: "todo", name: "Todo", category: "unstarted", position: 0, is_builtin: true, color: "#64748b" },
            { key: "done", name: "Done", category: "done", position: 1, is_builtin: true, color: "#10b981" },
          ],
        });
      }
      if (path === "/api/agents") return Response.json({ agents: [] });
      if (path === "/api/squads") return Response.json({ squads: [] });
      return Response.json({});
    },
  );

  const filterButton = await screen.findByRole("button", { name: new RegExp(t("projectSelfCompletedCount"), "u") });
  expect(within(filterButton).getByText("1")).toBeTruthy();
  fireEvent.click(filterButton);
  expect(onFilterTasks).toHaveBeenCalledOnce();
  expect(screen.getByTestId("project-filter").textContent).toBe(JSON.stringify({ selfCompleted: true }));
});
