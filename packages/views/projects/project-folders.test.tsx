import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { ProjectPage } from "./project-page";
import { ProjectsPage } from "./projects-page";
import { mountProject, project, projectPath, projectsPath } from "./project-test-support";

const now = "2026-12-01T00:00:00Z";

function makeFolder(overrides: Record<string, unknown> = {}) {
  return {
    id: "folder-1",
    workspace_id: "one",
    name: "Platform",
    position: 0,
    created_by: "alice",
    created_at: now,
    updated_at: now,
    ...overrides,
  };
}

test("owner creates, groups by, collapses, renames, and deletes project folders; moves projects via menu and drag-and-drop", async () => {
  let folders = [makeFolder(), makeFolder({ id: "hidden", name: "Empty folder", position: 1 })];
  let rows = [
    { ...project, folder_id: "folder-1" },
    { ...project, id: "project-2", name: "Beacon", icon: "B", folder_id: null },
  ];

  const { writes } = mountProject(<ProjectsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === projectsPath && method === "GET") return Response.json({ projects: rows });
    if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
    if (path === "/api/project-folders" && method === "GET") return Response.json({ folders });
    if (path === "/api/project-folders" && method === "POST") {
      const created = makeFolder({ id: "folder-2", name: input.name, position: folders.length });
      folders = [...folders, created];
      return Response.json(created, { status: 201 });
    }
    if (path === "/api/project-folders/reorder" && method === "POST") {
      const ids = input.folder_ids as string[];
      folders = ids.map((id, position) => ({ ...folders.find(folder => folder.id === id)!, position }));
      return new Response(null, { status: 204 });
    }
    if (path.startsWith("/api/project-folders/") && method === "PATCH") {
      const id = path.slice("/api/project-folders/".length);
      folders = folders.map(folder => (folder.id === id ? { ...folder, ...input } : folder));
      return Response.json(folders.find(folder => folder.id === id));
    }
    if (path.startsWith("/api/project-folders/") && method === "DELETE") {
      const id = path.slice("/api/project-folders/".length);
      folders = folders.filter(folder => folder.id !== id);
      rows = rows.map(row => (row.folder_id === id ? { ...row, folder_id: null } : row));
      return new Response(null, { status: 204 });
    }
    if (path.startsWith("/api/projects/") && method === "PATCH") {
      const id = path.slice("/api/projects/".length);
      rows = rows.map(row => (row.id === id ? { ...row, ...input } : row));
      return Response.json(rows.find(row => row.id === id));
    }
  });

  await screen.findByRole("link", { name: "Atlas" });
  expect(screen.getByRole("link", { name: "Beacon" })).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: t("projectScopeActive") }));

  // Create a second folder via header button -> auto-switches to folder grouping.
  fireEvent.click(screen.getByRole("button", { name: t("projectFolderCreate") }));
  const createDialog = within(await screen.findByRole("dialog", { name: t("projectFolderCreate") }));
  fireEvent.change(createDialog.getByLabelText(t("projectFolderNameLabel")), { target: { value: "Growth" } });
  fireEvent.click(createDialog.getByRole("button", { name: t("save") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const platformGroup = await screen.findByRole("region", { name: "Platform" });
  const growthGroup = screen.getByRole("region", { name: "Growth" });
  const noFolderGroup = screen.getByRole("region", { name: t("projectFolderNone") });

  expect(within(platformGroup).getByRole("link", { name: "Atlas" })).toBeTruthy();
  expect(within(growthGroup).getByText(t("projectFolderEmpty"))).toBeTruthy();
  expect(within(noFolderGroup).getByRole("link", { name: "Beacon" })).toBeTruthy();

  fireEvent.click(within(growthGroup).getByRole("button", { name: t("projectFolderActionsNamed", { name: "Growth" }) }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectFolderMoveUp") }));
  await waitFor(() => expect(writes).toContainEqual({
    path: "/api/project-folders/reorder", method: "POST", body: { folder_ids: ["folder-2", "folder-1", "hidden"] },
  }));

  // Collapse and expand Platform folder group.
  const collapseBtn = within(platformGroup).getByRole("button", { name: "Platform" });
  expect(collapseBtn.getAttribute("aria-expanded")).toBe("true");
  fireEvent.click(collapseBtn);
  expect(collapseBtn.getAttribute("aria-expanded")).toBe("false");
  expect(within(platformGroup).queryByRole("link", { name: "Atlas" })).toBeNull();
  fireEvent.click(collapseBtn);
  expect(within(platformGroup).getByRole("link", { name: "Atlas" })).toBeTruthy();

  // Drag Beacon from "No folder" onto Growth folder.
  const beaconRow = within(noFolderGroup).getByRole("row", { name: /Beacon/ });
  const dataStore: Record<string, string> = {};
  const dataTransfer = {
    effectAllowed: "move",
    dropEffect: "move",
    setData: (type: string, value: string) => { dataStore[type] = value; },
    getData: (type: string) => dataStore[type] ?? "",
  };
  fireEvent.dragStart(beaconRow, { dataTransfer });
  fireEvent.dragOver(growthGroup, { dataTransfer });
  fireEvent.drop(growthGroup, { dataTransfer });
  fireEvent.dragEnd(beaconRow, { dataTransfer });

  await waitFor(() => {
    expect(writes).toContainEqual({
      path: "/api/projects/project-2",
      method: "PATCH",
      body: { folder_id: "folder-2" },
    });
  });

  // Move Atlas out to "No folder" via row menu "Move to folder".
  const atlasRow = within(platformGroup).getByRole("row", { name: /Atlas/ });
  fireEvent.click(within(atlasRow).getByRole("button", { name: t("projectRowActionsNamed", { name: "Atlas" }) }));
  const moveItem = screen.getByRole("menuitem", { name: t("projectActionMoveToFolder") });
  fireEvent.click(moveItem);
  fireEvent.click(await screen.findByRole("menuitemradio", { name: t("projectFolderNone") }));
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: "/api/projects/project-1",
      method: "PATCH",
      body: { folder_id: null },
    });
  });

  // Rename Growth -> Product Growth.
  fireEvent.click(within(growthGroup).getByRole("button", { name: t("projectFolderActionsNamed", { name: "Growth" }) }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectFolderRename") }));
  const renameDialog = within(await screen.findByRole("dialog", { name: t("projectFolderRename") }));
  fireEvent.change(renameDialog.getByLabelText(t("projectFolderNameLabel")), { target: { value: "Product Growth" } });
  fireEvent.click(renameDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByRole("region", { name: "Product Growth" })).toBeTruthy();

  // Delete Product Growth -> Beacon moves back to "No folder".
  const renamedGroup = screen.getByRole("region", { name: "Product Growth" });
  fireEvent.click(within(renamedGroup).getByRole("button", { name: t("projectFolderActionsNamed", { name: "Product Growth" }) }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectFolderDelete") }));
  const confirmDialog = within(await screen.findByRole("dialog", { name: t("projectFolderConfirmDelete") }));
  fireEvent.click(confirmDialog.getByRole("button", { name: t("projectFolderConfirmDelete") }));
  await waitFor(() => expect(screen.queryByRole("region", { name: "Product Growth" })).toBeNull());
  expect(within(screen.getByRole("region", { name: t("projectFolderNone") })).getByRole("link", { name: "Beacon" })).toBeTruthy();
});

test("regular member cannot create or delete another user's folder, but can move a project from project detail properties", async () => {
  const current = { ...project, folder_id: null as string | null };
  const folder = makeFolder({ created_by: "owner-bob" });

  const { writes } = mountProject(<ProjectsPage />, (path, method) => {
    if (path === projectsPath && method === "GET") return Response.json({ projects: [current] });
    if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
    if (path === "/api/project-folders" && method === "GET") return Response.json({ folders: [folder] });
  }, "member");

  await screen.findByRole("link", { name: "Atlas" });
  expect(screen.queryByRole("button", { name: t("projectFolderCreate") })).toBeNull();

  // Switch to folder grouping via Display menu.
  fireEvent.click(screen.getByRole("button", { name: t("projectDisplayButton") }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: t("projectGroupFolder") }));
  const platformGroup = await screen.findByRole("region", { name: "Platform" });
  expect(within(platformGroup).queryByRole("button", { name: t("projectFolderActionsNamed", { name: "Platform" }) })).toBeNull();
  expect(writes).toEqual([]);
});

test("ProjectPage properties panel allows moving project into a folder when folders exist", async () => {
  let current = { ...project, folder_id: null as string | null };
  const folder = makeFolder();

  const { writes } = mountProject(
    <ProjectPage id={project.id} board={<div>Atlas board</div>} />,
    (path, method, body) => {
      if (path === projectPath && method === "GET") return Response.json(current);
      if (path === projectPath && method === "PATCH") {
        current = { ...current, ...(body as object) };
        return Response.json(current);
      }
      if (path === "/api/project-folders" && method === "GET") return Response.json({ folders: [folder] });
      if (path === "/api/pins" && method === "GET") return Response.json({ pins: [] });
      if (path === "/api/issues" && method === "GET") return Response.json({ issues: [], next_cursor: null });
      if (path === `${projectPath}/activities` && method === "GET") return Response.json({ activities: [] });
      if (path === `${projectPath}/subscription` && method === "GET") return Response.json({ subscribed: false, subscriber_count: 1 });
    },
    "member",
  );

  await screen.findByText("Atlas board");
  const sidebar = screen.getByRole("complementary", { name: t("projectDetails") });
  fireEvent.click(await within(sidebar).findByRole("button", { name: t("projectInlineFolderAria") }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Platform" }));
  await waitFor(() => {
    expect(writes).toContainEqual({
      path: projectPath,
      method: "PATCH",
      body: { folder_id: "folder-1" },
    });
  });
});
