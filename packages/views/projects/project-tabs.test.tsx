import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { ProjectPage } from "./project-page";
import { ProjectsPage } from "./projects-page";
import { mountProject, project, projectPath, projectsPath } from "./project-test-support";

test("projects list supports search and status filter", async () => {
  const beta = { ...project, id: "project-2", name: "Beta", status: "planned" };
  mountProject(<ProjectsPage />, path =>
    path === projectsPath ? Response.json({ projects: [project, beta] }) : undefined,
  );
  await screen.findByRole("link", { name: "Atlas" });
  expect(screen.getByRole("link", { name: "Beta" })).toBeTruthy();

  // Filter by status = planned.
  fireEvent.click(screen.getByRole("button", { name: t("projectFilterAllStatuses") }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: t("projectPlanned") }));
  expect(screen.queryByRole("link", { name: "Atlas" })).toBeNull();
  expect(screen.getByRole("link", { name: "Beta" })).toBeTruthy();

  // Search non-matching text shows empty state.
  fireEvent.change(screen.getByPlaceholderText(t("projectSearchPlaceholder")), { target: { value: "Nope" } });
  expect(screen.getByText(t("projectFilterEmptyTitle"))).toBeTruthy();
});

test("project detail switches between Tasks, Overview, Docs, and Activity tabs", async () => {
  const createdDocId = "doc-new-1";
  const { navigation, writes } = mountProject(
    <ProjectPage id={project.id} board={<div>Atlas board</div>} />,
    (path, method) => {
      if (path === projectPath && method === "GET") return Response.json(project);
      if (path.startsWith("/api/docs") && method === "GET") {
        return Response.json({
          docs: [{
            id: "doc-1", workspace_id: "one", project_id: project.id, parent_id: null,
            title: "Architecture Spec", slug: "arch-spec", icon: "", content_preview: "",
            position: 0, revision: 1, archived_at: null,
            created_by: "alice", updated_by: "alice",
            created_at: "2026-11-27T00:00:00Z", updated_at: "2026-11-27T00:00:00Z",
          }],
        });
      }
      if (path === "/api/docs" && method === "POST") {
        return Response.json({
          id: createdDocId, workspace_id: "one", project_id: project.id, parent_id: null,
          title: t("projectDocsUntitled"), slug: "untitled", icon: "", content: "",
          position: 1, revision: 1, archived_at: null,
          created_by: "alice", updated_by: "alice",
          created_at: "2026-11-27T00:00:00Z", updated_at: "2026-11-27T00:00:00Z",
        }, { status: 201 });
      }
      if (path === `${projectPath}/activities` && method === "GET") {
        return Response.json({
          activities: [{
            id: "11111111-1111-4111-8111-111111111111",
            issue_id: "iss-1",
            issue_identifier: "ACM-9",
            issue_title: "Ship tabs",
            actor: { type: "member", id: "alice" },
            action: "created",
            details: {},
            created_at: "2026-11-27T00:00:00Z",
          }],
        });
      }
    },
  );

  // Default tab is Tasks.
  expect(await screen.findByText("Atlas board")).toBeTruthy();

  // Switch to Overview tab.
  fireEvent.click(screen.getByRole("tab", { name: t("projectTabOverview") }));
  expect(screen.getByRole("heading", { name: t("projectOverviewDescription") })).toBeTruthy();

  // Switch to Docs tab -> shows existing project doc and creates a new doc.
  fireEvent.click(screen.getByRole("tab", { name: t("projectTabDocs") }));
  expect(await screen.findByRole("link", { name: "Architecture Spec" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: `+ ${t("projectDocsCreate")}` }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith(`/acme-inc/docs/${createdDocId}`));
  expect(writes.some(w => w.path === "/api/docs" && w.method === "POST")).toBe(true);

  // Switch to Activity tab -> shows aggregated project issue activity.
  fireEvent.click(screen.getByRole("tab", { name: t("projectTabActivity") }));
  expect(await screen.findByText("ACM-9")).toBeTruthy();
  expect(screen.getByText("Ship tabs")).toBeTruthy();
});

test("project activity tab formats status changes without uninterpolated placeholders", async () => {
  mountProject(
    <ProjectPage id={project.id} board={<div>Atlas board</div>} />,
    (path, method) => {
      if (path === projectPath && method === "GET") return Response.json(project);
      if (path === `${projectPath}/activities` && method === "GET") {
        return Response.json({
          activities: [
            {
              id: "11111111-1111-4111-8111-111111111112",
              issue_id: "iss-2",
              issue_identifier: "ACM-10",
              issue_title: "Cancel draft",
              actor: { type: "member", id: "alice" },
              action: "status_changed",
              details: { from: "todo", to: "cancelled" },
              created_at: "2026-11-27T00:00:00Z",
            },
            {
              id: "11111111-1111-4111-8111-111111111113",
              issue_id: "iss-3",
              issue_identifier: "ACM-11",
              issue_title: "Handoff review",
              actor: { type: "member", id: "alice" },
              action: "status_changed",
              details: {
                from: "todo",
                to: "in_review",
                handoff: { type: "member", id: "alice", from: null },
                reason: "workflow_switch",
              },
              created_at: "2026-11-27T00:01:00Z",
            },
            {
              id: "11111111-1111-4111-8111-111111111114",
              issue_id: "iss-4",
              issue_identifier: "ACM-12",
              issue_title: "Auto run start",
              actor: { type: "member", id: "alice" },
              action: "status_changed",
              details: { from: "todo", to: "in_progress", reason: "run_started" },
              created_at: "2026-11-27T00:02:00Z",
            },
          ],
        });
      }
    },
  );

  await screen.findByText("Atlas board");
  fireEvent.click(screen.getByRole("tab", { name: t("projectTabActivity") }));

  expect(await screen.findByText("ACM-10")).toBeTruthy();
  const manualLine = screen.getByText(/Alice 将状态从「待处理」改为「已取消」/);
  expect(manualLine.textContent).toBe("Alice 将状态从「待处理」改为「已取消」。");
  expect(manualLine.textContent).not.toContain("{reason}");
  expect(manualLine.textContent).not.toContain("{handoff}");

  const autoLine = screen.getByText(/因 Alice 切换工作流/);
  expect(autoLine.textContent).toBe(`因 Alice 切换工作流，状态从「${t("statusTodo")}」变为「${t("statusInReview")}」，交接给 Alice。`);

  expect(screen.getByText(t("runStartedAutoStatus", { to: t("statusInProgress") }))).toBeTruthy();
});
