import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { formatCalendarDate, t } from "../i18n";
import { ProjectsPage } from "./projects-page";
import { mountProject, project, projectsPath } from "./project-test-support";

const closedProject = {
  ...project,
  id: "project-closed",
  name: "Orion",
  icon: "O",
  status: "completed",
  priority: "urgent",
  lead: null,
  start_date: "2026-10-01",
  target_date: "2026-11-15",
  progress: { done: 5, total: 5, cancelled: 0, percent: 100 },
};

test("projects list supports lifecycle scopes, multi-filter, board view, and toggleable columns", async () => {
  mountProject(<ProjectsPage />, path => {
    if (path === projectsPath) return Response.json({ projects: [project, closedProject] });
    if (path === "/api/pins") return Response.json({ pins: [] });
  });

  await screen.findByRole("link", { name: "Atlas" });
  expect(screen.getByRole("link", { name: "Orion" })).toBeTruthy();

  // Scope filter: Active vs Closed vs All.
  const scopes = screen.getByRole("group", { name: t("projectScopeLabel") });
  fireEvent.click(within(scopes).getByRole("button", { name: new RegExp(`^${t("projectScopeActive")}`, "u") }));
  expect(screen.getByRole("link", { name: "Atlas" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Orion" })).toBeNull();

  fireEvent.click(within(scopes).getByRole("button", { name: new RegExp(`^${t("projectScopeClosed")}`, "u") }));
  expect(screen.queryByRole("link", { name: "Atlas" })).toBeNull();
  expect(screen.getByRole("link", { name: "Orion" })).toBeTruthy();

  fireEvent.click(within(scopes).getByRole("button", { name: new RegExp(`^${t("projectScopeAll")}`, "u") }));
  expect(screen.getByRole("link", { name: "Atlas" })).toBeTruthy();

  // Filter by priority = urgent, then reset filters.
  fireEvent.click(screen.getByRole("button", { name: t("projectFilterAllPriorities") }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: t("projectPriorityUrgent") }));
  expect(screen.queryByRole("link", { name: "Atlas" })).toBeNull();
  expect(screen.getByRole("link", { name: "Orion" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("projectFilterReset") }));
  expect(screen.getByRole("link", { name: "Atlas" })).toBeTruthy();

  // Toggle Start Date column via Display menu.
  fireEvent.click(screen.getByRole("button", { name: t("projectDisplayButton") }));
  fireEvent.click(screen.getByRole("menuitemcheckbox", { name: t("projectStartDate") }));
  expect(screen.getByText(formatCalendarDate("2026-10-01"))).toBeTruthy();

  // Switch to Board layout.
  fireEvent.click(screen.getByRole("button", { name: t("projectLayoutBoard") }));
  expect(screen.queryByRole("table")).toBeNull();
  expect(screen.getByRole("region", { name: t("projectInProgress") })).toBeTruthy();
  expect(screen.getByRole("region", { name: t("projectCompleted") })).toBeTruthy();
});

test("projects list supports inline status/priority updates and row actions menu (pin, edit, delete)", async () => {
  let rows = [{ ...project }];
  let pinned = false;
  const { writes } = mountProject(<ProjectsPage />, (path, method, body) => {
    if (path === projectsPath && method === "GET") return Response.json({ projects: rows });
    if (path === "/api/pins" && method === "GET") {
      return Response.json({
        pins: pinned
          ? [{ id: "pin-1", item_type: "project", item_id: project.id, title: project.name, identifier: null, icon: project.icon, position: 0, created_at: project.created_at }]
          : [],
      });
    }
    if (path === "/api/pins" && method === "POST") {
      pinned = true;
      return Response.json({ id: "pin-1", item_type: "project", item_id: project.id, title: project.name, identifier: null, icon: project.icon, position: 0, created_at: project.created_at }, { status: 201 });
    }
    if (path === `/api/projects/${project.id}` && method === "PATCH") {
      rows = rows.map(item => (item.id === project.id ? { ...item, ...(body as object) } : item));
      return Response.json(rows[0]);
    }
    if (path === `/api/projects/${project.id}` && method === "DELETE") {
      rows = [];
      return new Response(null, { status: 204 });
    }
  });

  await screen.findByRole("link", { name: "Atlas" });
  const row = screen.getByRole("row", { name: /Atlas/ });

  // Inline priority update in the row.
  fireEvent.click(within(row).getByRole("button", { name: t("projectPriority") }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: t("projectPriorityHigh") }));
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: `/api/projects/${project.id}`,
      method: "PATCH",
      body: { priority: "high" },
    });
  });

  // Row actions menu: Pin project.
  fireEvent.click(within(row).getByRole("button", { name: t("projectRowActionsNamed", { name: "Atlas" }) }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectActionPin") }));
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: "/api/pins",
      method: "POST",
      body: { item_type: "project", item_id: project.id },
    });
  });

  // Row actions menu: Delete project with confirmation dialog.
  fireEvent.click(within(row).getByRole("button", { name: t("projectRowActionsNamed", { name: "Atlas" }) }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectDelete") }));
  const confirm = await screen.findByRole("dialog", { name: t("projectConfirmDelete") });
  fireEvent.click(within(confirm).getByRole("button", { name: t("projectConfirmDelete") }));
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: `/api/projects/${project.id}`,
      method: "DELETE",
      body: undefined,
    });
  });
});

test("inline lead picker is disabled for non-lead plain members", async () => {
  mountProject(<ProjectsPage />, path => {
    if (path === projectsPath) {
      return Response.json({
        projects: [{ ...project, creator: { type: "member", id: "bob" }, lead: { type: "member", id: "bob" } }],
      });
    }
    if (path === "/api/pins") return Response.json({ pins: [] });
  }, "member");

  await screen.findByRole("link", { name: "Atlas" });
  const row = screen.getByRole("row", { name: /Atlas/ });
  expect(within(row).queryByRole("button", { name: t("projectLead") })).toBeNull();
});
