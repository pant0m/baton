import { createMemoryStorage } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { IssueViewProvider } from "../shared/issue-view-provider";
import { ProjectPage } from "./project-page";
import { mountProject, project, projectPath } from "./project-test-support";

const now = "2026-12-01T00:00:00Z";

function makeIssue(id: string, overrides: Record<string, unknown> = {}) {
  return {
    id,
    number: 1,
    identifier: `ACM-${id}`,
    title: `Task ${id}`,
    description: "",
    status_key: "todo",
    priority: "medium",
    assignee: { type: "member", id: "alice" },
    creator: { type: "member", id: "alice" },
    project_id: project.id,
    parent_id: null,
    start_date: null,
    due_date: null,
    duplicate_of_id: null,
    duplicate_of_identifier: null,
    unread: false,
    subscribed: true,
    subscriber_ids: ["alice"],
    position: 1000,
    revision: 1,
    created_at: now,
    updated_at: now,
    sub_issue_count: 0,
    sub_issue_done_count: 0,
    waiting_count: 0,
    has_cancelled_blocker: false,
    labels: [{ id: "lbl-1", name: "Backend", color: "#3b82f6" }],
    ...overrides,
  };
}

test("project detail keeps sidebar persistent across tabs, syncs ?tab= URL, and edits properties inline", async () => {
  let current = { ...project };
  const { writes, navigation } = mountProject(
    <IssueViewProvider storage={createMemoryStorage()}>
      <ProjectPage id={project.id} board={<div>Atlas board</div>} />
    </IssueViewProvider>,
    (path, method, body) => {
      if (path === projectPath && method === "GET") return Response.json(current);
      if (path === projectPath && method === "PATCH") {
        current = { ...current, ...(body as object) };
        return Response.json(current);
      }
      if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
      if (path === "/api/pins" && method === "POST") {
        return Response.json({
          id: "pin-p1", item_type: "project", item_id: project.id, title: project.name,
          identifier: null, icon: project.icon, position: 0, created_at: now,
        }, { status: 201 });
      }
      if (path === "/api/issues" && method === "GET") {
        return Response.json({ issues: [makeIssue("1"), makeIssue("2", { status_key: "done" })], next_cursor: null });
      }
      if (path === `${projectPath}/activities` && method === "GET") {
        return Response.json({
          activities: [{
            id: "11111111-1111-4111-8111-111111111111",
            issue_id: "1",
            issue_identifier: "ACM-1",
            issue_title: "Task 1",
            actor: { type: "member", id: "alice" },
            action: "created",
            details: {},
            created_at: now,
          }],
        });
      }
    },
  );

  await screen.findByText("Atlas board");
  const sidebar = screen.getByRole("complementary", { name: t("projectDetails") });

  // Inline status update in sidebar.
  fireEvent.click(within(sidebar).getByRole("button", { name: t("projectInlineStatusAria") }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: t("projectPaused") }));
  await waitFor(() => {
    expect(writes).toContainEqual({ path: projectPath, method: "PATCH", body: { status: "paused" } });
  });

  // Breakdown card shows assignee & label counts.
  expect(await within(sidebar).findByRole("heading", { name: t("projectBreakdownHeading") })).toBeTruthy();
  fireEvent.click(within(sidebar).getByRole("button", { name: t("projectBreakdownByLabel") }));
  expect(await within(sidebar).findByText("Backend")).toBeTruthy();

  // Header overflow menu pins the project.
  fireEvent.click(screen.getByRole("button", { name: t("projectRowActions") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectActionPin") }));
  await waitFor(() => {
    expect(writes).toContainEqual({ path: "/api/pins", method: "POST", body: { item_type: "project", item_id: project.id } });
  });

  // Switch to Overview tab: sidebar stays visible, URL syncs ?tab=overview, description is inline editable.
  fireEvent.click(screen.getByRole("tab", { name: t("projectTabOverview") }));
  expect(navigation.replace).toHaveBeenCalledWith(expect.stringContaining("tab=overview"));
  expect(screen.getByRole("complementary", { name: t("projectDetails") })).toBeTruthy();

  const descInput = screen.getByLabelText(t("projectOverviewDescription"));
  fireEvent.change(descInput, { target: { value: "Updated mission brief" } });
  fireEvent.blur(descInput);
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: projectPath,
      method: "PATCH",
      body: { description: "Updated mission brief" },
    });
  });

  // Recent activity preview in sidebar jumps to Activity tab on "View all".
  const viewAll = await within(screen.getByRole("complementary", { name: t("projectDetails") }))
    .findByRole("button", { name: t("projectRecentActivityViewAll") });
  fireEvent.click(viewAll);
  expect(screen.getByRole("tab", { name: t("projectTabActivity") }).getAttribute("aria-selected")).toBe("true");
});

test("project overview flushes pending debounced description edit when switching tabs", async () => {
  let current = { ...project };
  const { writes } = mountProject(
    <ProjectPage id={project.id} board={<div>Atlas board</div>} />,
    (path, method, body) => {
      if (path === projectPath && method === "GET") return Response.json(current);
      if (path === projectPath && method === "PATCH") {
        current = { ...current, ...(body as object) };
        return Response.json(current);
      }
      if (path === "/api/pins") return Response.json({ pins: [] });
      if (path === "/api/issues") return Response.json({ issues: [], next_cursor: null });
      if (path === `${projectPath}/activities`) return Response.json({ activities: [] });
    },
  );

  await screen.findByText("Atlas board");
  fireEvent.click(screen.getByRole("tab", { name: t("projectTabOverview") }));
  const descInput = screen.getByLabelText(t("projectOverviewDescription"));
  fireEvent.change(descInput, { target: { value: "Flushed on tab switch" } });
  // Immediately switch away without blurring or waiting for debounce timer.
  fireEvent.click(screen.getByRole("tab", { name: t("projectTabTasks") }));

  await waitFor(() => {
    expect(writes).toContainEqual({
      path: projectPath,
      method: "PATCH",
      body: { description: "Flushed on tab switch" },
    });
  });
});
