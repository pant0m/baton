import { createMemoryStorage, workKeys } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { formatCalendarDate, t } from "../i18n";
import { IssueViewProvider } from "../shared/issue-view-provider";
import { IssueBoard } from "../issues/issues-page";
import { failure } from "../settings/settings-test-support";
import { click, expectFieldError, fill, me, workspace } from "../test-support";
import { ProjectPage } from "./project-page";
import { ProjectsPage } from "./projects-page";
import { defaultWorkflow, mountProject, previewPath, project, projectPath, projectsPath, repository, resourcesPath } from "./project-test-support";

function submitCreate() {
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: t("projectCreateSubmit") }));
}

function chooseProjectProperty(label: string, option: string) {
  const dialog = within(screen.getByRole("dialog", { name: t("projectCreate") }));
  fireEvent.click(dialog.getByRole("button", { name: label }));
  fireEvent.click(within(dialog.getByRole("menu", { name: label })).getByRole("menuitemradio", { name: option }));
}

test("project list shows progress and new projects bind the preselected default workflow by ID", async () => {
  const created = { ...project, id: "new", name: "Orion", workflow_id: "default" };
  const { writes, navigation } = mountProject(<ProjectsPage />, (path, method) => {
    if (path === projectsPath && method === "POST") return Response.json(created, { status: 201 });
  });
  const link = await screen.findByRole("link", { name: "Atlas" });
  expect(link.getAttribute("href")).toBe("/acme-inc/projects/project-1");
  expect(screen.getByRole("progressbar").getAttribute("value")).toBe("38");
  for (const value of ["A", "3 / 8", "Alice", formatCalendarDate("2026-12-01"), t("projectInProgress"),
    t("projectCancelledCount", { count: 2 })]) expect(screen.getByText(value)).toBeTruthy();
  click(t("projectCreate"));
  const dialog = within(screen.getByRole("dialog", { name: t("projectCreate") }));
  expect(dialog.getByText(t("projectCreateBreadcrumb", { workspace: workspace.name }))).toBeTruthy();
  for (const [label, value] of [
    [t("projectStatus"), t("projectPlanned")], [t("projectPriority"), t("projectPriorityNone")],
    [t("projectWorkflowLabel"), defaultWorkflow.name], [t("projectVisibilityLabel"), t("projectVisibilityWorkspaceShort")],
  ]) expect(dialog.getByRole("button", { name: label }).textContent).toBe(value);
  fireEvent.click(dialog.getByRole("button", { name: t("projectWorkflowLabel") }));
  const choices = within(dialog.getByRole("menu", { name: t("projectWorkflowLabel") }));
  const defaultChoice = t("projectWorkflowDefaultLabel", { name: defaultWorkflow.name });
  expect(choices.getAllByRole("menuitemradio")).toHaveLength(3);
  expect(choices.getByRole("menuitemradio", { name: defaultChoice, checked: true })).toBeTruthy();
  fireEvent.keyDown(choices.getByRole("menuitemradio", { name: defaultChoice }), { key: "Escape" });
  fill(t("projectCreateTitle"), " Orion ");
  submitCreate();
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/projects/new"));
  expect(writes).toEqual([{ path: projectsPath, method: "POST", body: { name: "Orion", workflow_id: "default" } }]);
});

test("create stays disabled until the title contains non-whitespace text and supports expand toggle and Escape", async () => {
  const { writes } = mountProject(<ProjectsPage />);
  await screen.findByRole("link", { name: "Atlas" });
  click(t("projectCreate"));
  const dialogEl = screen.getByRole("dialog", { name: t("projectCreate") });
  const dialog = within(dialogEl);
  const submit = dialog.getByRole("button", { name: t("projectCreateSubmit") });
  expect(submit).toHaveProperty("disabled", true);
  fill(t("projectCreateTitle"), "  ");
  expect(submit).toHaveProperty("disabled", true);
  fireEvent.keyDown(dialog.getByRole("textbox", { name: t("projectCreateTitle") }), { key: "Enter", metaKey: true });
  expect(writes).toEqual([]);
  fill(t("projectCreateTitle"), "Orion");
  expect(submit).toHaveProperty("disabled", false);

  const expand = dialog.getByRole("button", { name: t("projectCreateExpand"), pressed: false });
  fireEvent.click(expand);
  const collapse = dialog.getByRole("button", { name: t("projectCreateCollapse"), pressed: true });
  expect(dialogEl.className).toContain("max-w-4xl");
  fireEvent.click(collapse);
  expect(dialog.getByRole("button", { name: t("projectCreateExpand"), pressed: false })).toBeTruthy();

  fireEvent(dialogEl, new Event("cancel", { cancelable: true }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: t("projectCreate") })).toBeNull());
});

test("create blocks a target date before the start date with a valid name", async () => {
  const { writes, navigation } = mountProject(<ProjectsPage />);
  await screen.findByText("Alice");
  click(t("projectCreate"));
  fill(t("projectCreateTitle"), "Orion");
  click(t("projectMoreProperties"));
  fill(t("projectStartDate"), "2026-12-02");
  fill(t("projectTargetDate"), "2026-12-01");
  click(t("projectMoreProperties"));
  submitCreate();
  expectFieldError(t("projectTargetDate"), t("projectDateOrder"));
  expect(writes).toEqual([]);
  expect(navigation.push).not.toHaveBeenCalled();
});

test.each(["metaKey", "ctrlKey"] as const)("create submits from the description with %s+Enter", async modifier => {
  const created = { ...project, id: "new", name: "Orion", workflow_id: "default" };
  const { writes, navigation } = mountProject(<ProjectsPage />, (path, method) =>
    path === projectsPath && method === "POST" ? Response.json(created, { status: 201 }) : undefined);
  await screen.findByRole("link", { name: "Atlas" });
  click(t("projectCreate"));
  fill(t("projectCreateTitle"), "Orion");
  const description = screen.getByRole("textbox", { name: t("projectCreateDescription") });
  fireEvent.keyDown(description, { key: "Enter", [modifier]: true, isComposing: true });
  expect(writes).toEqual([]);
  fireEvent.keyDown(description, { key: "Enter", [modifier]: true });
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/projects/new"));
  expect(writes).toEqual([{ path: projectsPath, method: "POST", body: { name: "Orion", workflow_id: "default" } }]);
});

test("project list uses API order and displays a former-member lead", async () => {
  mountProject(<ProjectsPage />, path => path === projectsPath ? Response.json({
    projects: [{ ...project, id: "z", name: "Zeta", lead: { type: "member", id: "former" } }, project],
  }) : undefined);
  await screen.findByRole("link", { name: "Zeta" });
  expect(screen.getAllByRole("link").map(link => link.textContent)).toEqual(["Zeta", "Atlas"]);
  expect(screen.getByText(t("workflowFormerMember"))).toBeTruthy();
});

test("an empty project list shows one create action inside the empty state", async () => {
  mountProject(<ProjectsPage />, path => path === projectsPath ? Response.json({ projects: [] }) : undefined);
  expect(await screen.findByText(t("projectEmptyTitle"))).toBeTruthy();
  expect(screen.getByText(t("projectEmpty"))).toBeTruthy();
  await waitFor(() => expect(screen.getByRole("button", { name: t("projectCreate") })).toHaveProperty("disabled", false));
  expect(screen.queryByRole("table")).toBeNull();
  click(t("projectCreate"));
  expect(screen.getByRole("dialog", { name: t("projectCreate") })).toBeTruthy();
});

test("a member save sends only changed fields and preserves unknown status and priority", async () => {
  let current: Omit<typeof project, "target_date"> & { target_date: string | null } = {
    ...project, status: "incoming", priority: "new-priority",
  };
  const { writes } = mountProject(<ProjectPage id={project.id} board={<div>Atlas board</div>} />, (path, method) => {
    if (path === projectPath && method === "GET") return Response.json(current);
    if (path === projectPath && method === "PATCH") {
      current = { ...current, description: "Milestones", target_date: null };
      return Response.json(current);
    }
  }, "member");
  await screen.findByRole("heading", { name: "Atlas" });
  expect(screen.getByText("Atlas board")).toBeTruthy();
  expect(screen.getByText(t("projectUnknownStatus"))).toBeTruthy();
  expect(screen.getByText(t("projectUnknownPriority"))).toBeTruthy();
  expect(screen.getByText("38%")).toBeTruthy();
  await screen.findByText("Alice");
  click(t("projectEdit"));
  const dialog = screen.getByRole("dialog");
  for (const [label, unknownLabel] of [
    ["projectStatus", "projectUnknownStatus"], ["projectPriority", "projectUnknownPriority"],
  ] as const) {
    const select = within(dialog).getByLabelText<HTMLSelectElement>(t(label));
    const unknown = within(select).getByRole<HTMLOptionElement>("option", { name: t(unknownLabel) });
    expect(unknown.selected).toBe(true);
    expect(unknown.disabled).toBe(true);
  }
  fill(t("workflowDescription"), "Milestones");
  fill(t("projectTargetDate"), "");
  click(t("save"));
  await screen.findByText("Milestones");
  expect(writes).toEqual([{ path: projectPath, method: "PATCH", body: { description: "Milestones", target_date: null } }]);
});

test("project edit shows forbidden from the server and keeps the draft", async () => {
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) =>
    path === projectPath && method === "PATCH" ? failure("forbidden", 403) : undefined);
  await screen.findByRole("heading", { name: "Atlas" });
  await screen.findByText("Alice");
  click(t("projectEdit"));
  fill(t("projectName"), "Orion");
  click(t("save"));
  await screen.findByText(t("errorForbidden"));
  expect((screen.getByLabelText(t("projectName")) as HTMLInputElement).value).toBe("Orion");
  expect(writes).toEqual([{ path: projectPath, method: "PATCH", body: { name: "Orion" } }]);
});

test("project 404 shows the not-found state with a link back", async () => {
  mountProject(<ProjectPage id={project.id} />, path => path === projectPath ? failure("not_found", 404) : undefined);
  expect(await screen.findByRole("heading", { name: t("projectNotFound") })).toBeTruthy();
  expect(screen.getByRole("link", { name: t("projectBackToList") }).getAttribute("href")).toBe("/acme-inc/projects");
  expect(screen.queryByRole("button", { name: t("retry") })).toBeNull();
});

function projectWithBoard() {
  return <IssueViewProvider storage={createMemoryStorage()}>
    <ProjectPage id={project.id} board={<IssueBoard projectId={project.id} />} />
  </IssueViewProvider>;
}

test("confirmed project delete keeps issues and avoids detail reads or alerts before navigation", async () => {
  let deleted = false;
  let detailReads = 0;
  let finishDetailRefresh!: (response: Response) => void;
  const detailRefresh = new Promise<Response>(resolve => { finishDetailRefresh = resolve; });
  let finishRefresh!: (response: Response) => void;
  const refresh = new Promise<Response>(resolve => { finishRefresh = resolve; });
  const readsAfterDelete: string[] = [];
  const { client, writes, navigation } = mountProject(<>
    {projectWithBoard()}
    <ProjectsPage />
  </>, (path, method) => {
    if (path === "/api/issues") return Response.json({ issues: [], next_cursor: null });
    if (path === projectPath && method === "DELETE") {
      deleted = true;
      return new Response(null, { status: 204 });
    }
    if (deleted && method === "GET") {
      readsAfterDelete.push(path);
      if (path === projectPath) return failure("not_found", 404);
      if (path === projectsPath) return refresh;
    }
    if (path === projectPath && method === "GET" && ++detailReads === 2) return detailRefresh;
  }, "member");
  await screen.findByRole("heading", { name: "Atlas" });
  await screen.findByText(t("projectResourcesEmpty"));
  await screen.findByRole("link", { name: "Atlas" });
  expect(screen.getByRole("heading", { name: t("issues") })).toBeTruthy();
  const queryKey = workKeys.project(workspace.id, project.id);
  act(() => { void client.refetchQueries({ queryKey, exact: true }); });
  expect(detailReads).toBe(2);
  expect(client.getQueryState(queryKey)?.fetchStatus).toBe("fetching");
  click(t("projectRowActions"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectDelete") }));
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByText(t("projectDeleteWarning"))).toBeTruthy();
  expect(writes).toEqual([]);
  const confirm = within(dialog).getByRole("button", { name: t("projectConfirmDelete") });
  fireEvent.click(confirm);
  await waitFor(() => expect(readsAfterDelete).toContain(projectsPath));
  expect(navigation.push).not.toHaveBeenCalled();
  expect(screen.queryAllByRole("alert")).toHaveLength(0);
  expect(readsAfterDelete.filter(path => [projectPath, resourcesPath, previewPath].includes(path))).toEqual([]);
  finishDetailRefresh(Response.json(project));
  finishRefresh(Response.json({ projects: [] }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/projects"));
  expect(writes).toEqual([{ path: projectPath, method: "DELETE", body: undefined }]);
  expect(readsAfterDelete.filter(path => [projectPath, resourcesPath, previewPath].includes(path))).toEqual([]);
  expect(screen.queryAllByRole("alert")).toHaveLength(0);
});

test("a failed project delete restores the board and resumes detail and resource reads", async () => {
  let finish!: (response: Response) => void;
  const deletion = new Promise<Response>(resolve => { finish = resolve; });
  let refreshed = false;
  const { client, fetch, navigation, writes } = mountProject(projectWithBoard(), (path, method) => {
    if (path === "/api/issues") return Response.json({ issues: [], next_cursor: null });
    if (path === projectPath && method === "DELETE") return deletion;
    if (path === projectPath && refreshed) return Response.json({ ...project, progress: { ...project.progress, percent: 75 } });
    if (path === resourcesPath && refreshed) return Response.json({ resources: [repository] });
  });
  await screen.findByRole("heading", { name: "Atlas" });
  await screen.findByText(t("projectResourcesEmpty"));
  expect(screen.getByRole("heading", { name: t("issues") })).toBeTruthy();
  click(t("projectRowActions"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectDelete") }));
  const dialog = within(screen.getByRole("dialog"));
  const confirm = dialog.getByRole("button", { name: t("projectConfirmDelete") });
  fireEvent.click(confirm);
  await waitFor(() => expect(confirm).toHaveProperty("disabled", true));
  expect(writes).toEqual([{ path: projectPath, method: "DELETE", body: undefined }]);
  fetch.mockClear();
  refreshed = true;
  await act(async () => {
    await client.invalidateQueries({ queryKey: workKeys.project(workspace.id, project.id), exact: true });
    await client.invalidateQueries({ queryKey: workKeys.projectResources(workspace.id, project.id), exact: true });
  });
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.queryByRole("heading", { name: t("issues") })).toBeNull();
  finish(failure("forbidden", 403));
  await dialog.findByText(t("errorForbidden"));
  expect(await screen.findByText(repository.label)).toBeTruthy();
  expect(await screen.findByText("75%")).toBeTruthy();
  expect(screen.getByRole("heading", { name: "Atlas" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: t("issues") })).toBeTruthy();
  expect(navigation.push).not.toHaveBeenCalled();
});

test("project details sit in a collapsible side panel next to the board", async () => {
  mountProject(projectWithBoard(), path =>
    path === "/api/issues" ? Response.json({ issues: [], next_cursor: null }) : undefined);
  await screen.findByRole("heading", { name: "Atlas" });
  const toggle = screen.getByRole("button", { name: t("projectDetails") });
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  const panel = screen.getByRole("complementary", { name: t("projectDetails") });
  expect(toggle.getAttribute("aria-controls")).toBe(panel.id);
  expect(within(panel).getByRole("heading", { name: t("projectProgress") })).toBeTruthy();
  expect(await within(panel).findByText(t("projectResourcesEmpty"))).toBeTruthy();
  expect(within(panel).getByText(t("projectInProgress"))).toBeTruthy();
  expect(within(panel).queryByRole("heading", { name: t("issues") })).toBeNull();

  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("complementary", { name: t("projectDetails") })).toBeNull();
  expect(screen.queryByRole("heading", { name: t("projectResources") })).toBeNull();
  expect(screen.getByRole("heading", { name: t("issues") })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("projectEdit") })).toBeTruthy();

  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(within(screen.getByRole("complementary", { name: t("projectDetails") }))
    .getByRole("heading", { name: t("projectResources") })).toBeTruthy();
});

test("known status and priority open as selected options without placeholders", async () => {
  mountProject(<ProjectPage id={project.id} />);
  await screen.findByText("Alice");
  click(t("projectEdit"));
  const dialog = screen.getByRole("dialog");
  for (const [label, value] of [["projectStatus", "in_progress"], ["projectPriority", "medium"]] as const) {
    const select = within(dialog).getByLabelText<HTMLSelectElement>(t(label));
    expect(select.value).toBe(value);
    expect(Array.from(select.options).every(option => option.value && !option.disabled)).toBe(true);
  }
});

test("editing another field preserves a former member lead and clearing it sends null", async () => {
  let current: Omit<typeof project, "lead"> & { lead: typeof project.lead | null } = {
    ...project, lead: { type: "member", id: "former" },
  };
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path !== projectPath) return;
    if (method === "PATCH") {
      current = writes.length === 1 ? { ...current, description: "Milestones" } : { ...current, lead: null };
    }
    return Response.json(current);
  });
  await screen.findByText(t("workflowFormerMember"));
  click(t("projectEdit"));
  fill(t("workflowDescription"), "Milestones");
  click(t("save"));
  await screen.findByText("Milestones");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: projectPath, method: "PATCH", body: { description: "Milestones" } }]);

  click(t("projectEdit"));
  fill(t("projectLead"), "");
  click(t("save"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes[1]).toEqual({ path: projectPath, method: "PATCH", body: { lead: null } });
});

test("project name and icon length checks match the server", async () => {
  const { writes } = mountProject(<ProjectsPage />, (path, method) =>
    path === projectsPath && method === "POST" ? Response.json({ ...project, workflow_id: "default" }, { status: 201 }) : undefined);
  await screen.findByRole("link", { name: "Atlas" });
  click(t("projectCreate"));
  click(t("projectIcon"));
  const name = "\u{1F600}".repeat(80);
  const iconTooLong = "a" + "\u0301".repeat(8);
  fill(t("projectCreateTitle"), name + "x");
  for (const icon of ["AB", iconTooLong]) {
    fill(t("projectIconCustom"), icon);
    submitCreate();
    expectFieldError(t("projectCreateTitle"), t("projectNameTooLong"));
    expectFieldError(t("projectIconCustom"), t("projectIconInvalid"));
    expect(writes).toEqual([]);
  }
  const icon = "\u{1F469}\u200D\u{1F4BB}";
  fill(t("projectCreateTitle"), name);
  fill(t("projectIconCustom"), icon);
  submitCreate();
  await waitFor(() => expect(writes).toEqual([{ path: projectsPath, method: "POST", body: { name, icon, workflow_id: "default" } }]));
});

test("server project name validation uses the generic field message", async () => {
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) =>
    path === projectPath && method === "PATCH" ? failure("validation", 400, { field: "name" }) : undefined);
  await screen.findByText("Alice");
  click(t("projectEdit"));
  fill(t("projectName"), "Orion");
  click(t("save"));
  await screen.findByText(t("errorValidation"));
  expectFieldError(t("projectName"), t("errorValidation"));
  expect(writes).toEqual([{ path: projectPath, method: "PATCH", body: { name: "Orion" } }]);
});

test.each([
  { role: "owner", actor: "other", lead: "other", allowed: true },
  { role: "admin", actor: "other", lead: "other", allowed: true },
  { role: "member", actor: me.user.id, lead: "other", allowed: true },
  { role: "member", actor: "other", lead: me.user.id, allowed: true },
  { role: "member", actor: "other", lead: "other", allowed: false },
] as const)("project lead control follows the write rule ($role, $actor, $lead)", async ({ role, actor, lead, allowed }) => {
  mountProject(<ProjectPage id={project.id} />, path => path === projectPath ? Response.json({
    ...project, creator: { type: "member", id: actor }, lead: { type: "member", id: lead },
  }) : undefined, role);
  await screen.findByRole("heading", { name: project.name });
  await waitFor(() => expect(screen.getByRole("button", { name: t("projectEdit") })).toHaveProperty("disabled", false));
  click(t("projectEdit"));
  expect(!!within(screen.getByRole("dialog")).queryByLabelText(t("projectLead"))).toBe(allowed);
});

test("a plain member can choose a lead on project create", async () => {
  mountProject(<ProjectsPage />, undefined, "member");
  await screen.findByText("Alice");
  click(t("projectCreate"));
  const dialog = within(screen.getByRole("dialog"));
  expect(dialog.queryByRole("button", { name: t("projectLead") })).toBeNull();
  click(t("projectMoreProperties"));
  expect(dialog.getByRole("button", { name: t("projectLead") })).toBeTruthy();
});

test("project and resource panels display truncation and truncated membership uses a neutral lead label", async () => {
  const headers = { "X-Baton-Truncated": "true" };
  mountProject(<><ProjectsPage /><ProjectPage id={project.id} /></>, path => {
    if (path === "/api/members") return Response.json({ members: [] }, { headers });
    if (path === projectsPath) return Response.json({ projects: [project] }, { headers });
    if (path === resourcesPath) return Response.json({ resources: [repository] }, { headers });
  });
  await screen.findByText(t("projectsTruncated"));
  await screen.findByText(t("projectResourcesTruncated"));
  expect(screen.queryByText(t("workflowFormerMember"))).toBeNull();
  expect(within(screen.getByRole("row", { name: /Atlas/ })).getByText(t("issueMemberUnavailable"))).toBeTruthy();
});

test("project header shows the active workflow badge for custom and default workflows", async () => {
  const customView = mountProject(<ProjectPage id={project.id} />);
  const customBadge = await screen.findByRole("link", { name: t("workflowHeaderBadge", { name: "Delivery" }) });
  expect(customBadge.getAttribute("href")).toBe("/acme-inc/settings/workflows/flow");
  customView.unmount();

  mountProject(<ProjectPage id={project.id} />, path => path === projectPath
    ? Response.json({
      ...project, workflow_id: "default",
      lead: { type: "member", id: "bob" }, creator: { type: "member", id: "bob" },
    }) : undefined, "member");
  const defaultBadge = await screen.findByRole("link", { name: t("workflowHeaderBadge", { name: "Default" }) });
  expect(defaultBadge.getAttribute("href")).toBe("/acme-inc/settings/workflows/default");
  const panel = screen.getByRole("complementary", { name: t("projectDetails") });
  expect(within(panel).getByRole("link", { name: "Default" }).getAttribute("href")).toBe("/acme-inc/settings/workflows/default");
  expect(within(panel).getByText(t("workflowDefault"))).toBeTruthy();
  expect(screen.queryByLabelText(t("workflows"))).toBeNull();
});

test("project header degrades gracefully without an alert when workflows cannot load for a member", async () => {
  mountProject(<ProjectPage id={project.id} />, path => {
    if (path === projectPath) {
      return Response.json({ ...project, lead: { type: "member", id: "bob" }, creator: { type: "member", id: "bob" } });
    }
    if (path === "/api/workflows") return failure("network", 503);
  }, "member");
  await screen.findByRole("heading", { name: "Atlas" });
  await screen.findByText(t("projectResourcesEmpty"));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByRole("link", { name: new RegExp(`^${t("workflows")}`) })).toBeNull();
});

test("project creation sends selected chips and additional properties, then associates the Git repository", async () => {
  const created = { ...project, id: "proj-git", name: "Nebula", workflow_id: "branch" };
  const { writes, navigation } = mountProject(<ProjectsPage />, (path, method, body) => {
    if (path === projectsPath && method === "POST") return Response.json(created, { status: 201 });
    if (path === "/api/projects/proj-git/resources" && method === "POST") {
      return Response.json({
        ...repository,
        id: "res-git",
        project_id: "proj-git",
        label: (body as { label?: string }).label ?? "",
        ref: { url: "https://github.com/acme/nebula.git", git_ref: null },
      }, { status: 201 });
    }
  });

  await screen.findByRole("link", { name: "Atlas" });
  click(t("projectCreate"));
  const dialog = within(screen.getByRole("dialog", { name: t("projectCreate") }));

  fill(t("projectCreateTitle"), "Nebula");
  fill(t("projectCreateDescription"), "Release tracking");
  fireEvent.click(dialog.getByRole("button", { name: t("projectIcon") }));
  fireEvent.click(dialog.getByRole("button", { name: "🚀" }));
  chooseProjectProperty(t("projectStatus"), t("projectInProgress"));
  chooseProjectProperty(t("projectPriority"), t("projectPriorityHigh"));
  chooseProjectProperty(t("projectWorkflowLabel"), "Branch");
  chooseProjectProperty(t("projectVisibilityLabel"), t("projectVisibilityPrivateOption"));
  expect(dialog.queryByLabelText(t("projectStartDate"))).toBeNull();
  expect(dialog.queryByRole("button", { name: t("projectInitialResourceGit") })).toBeNull();
  click(t("projectMoreProperties"));
  chooseProjectProperty(t("projectLead"), "Alice");
  fill(t("projectStartDate"), "2026-12-01");
  fill(t("projectTargetDate"), "2026-12-02");
  fireEvent.click(dialog.getByRole("button", { name: t("projectInitialResourceGit") }));
  fill(t("projectRepositoryUrl"), "https://github.com/acme/nebula.git");
  click(t("projectMoreProperties"));
  submitCreate();

  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/projects/proj-git"));
  expect(writes).toEqual([
    {
      path: projectsPath, method: "POST",
      body: {
        name: "Nebula", icon: "🚀", description: "Release tracking", status: "in_progress", priority: "high",
        lead: { type: "member", id: "alice" }, visibility: "private", start_date: "2026-12-01", target_date: "2026-12-02",
        workflow_id: "branch",
      },
    },
    {
      path: "/api/projects/proj-git/resources",
      method: "POST",
      body: {
        kind: "repository",
        label: "nebula",
        ref: { url: "https://github.com/acme/nebula.git" },
      },
    },
  ]);
});

test("project creation validates and associates a local directory with an online machine", async () => {
  const created = { ...project, id: "proj-local", name: "LocalApp", workflow_id: "default" };
  const { writes, navigation } = mountProject(<ProjectsPage />, (path, method) => {
    if (path === "/api/runtimes" && method === "GET") {
      return Response.json({
        runtimes: [{
          id: "rt-1", workspace_id: workspace.id, owner_user_id: "alice", machine_id: "mac-studio",
          machine_name: "Mac Studio", cli_kind: "claude", cli_version: "2.0.0", max_concurrency: 2,
          boot_id: "b1", generation: 1, last_heartbeat_at: "2026-11-30T00:00:00Z",
          created_at: "2026-11-30T00:00:00Z", updated_at: "2026-11-30T00:00:00Z", online: true,
        }],
      });
    }
    if (path === projectsPath && method === "POST") return Response.json(created, { status: 201 });
    if (path === "/api/projects/proj-local/resources" && method === "POST") {
      return Response.json({
        id: "res-local",
        project_id: "proj-local",
        kind: "local_directory",
        label: "local-app",
        position: 0,
        ref: { machine_id: "mac-studio", path: "/Users/alice/local-app", mode: "in_place" },
        created_by: "alice",
        created_at: "2026-11-30T00:00:00Z",
        updated_at: "2026-11-30T00:00:00Z",
      }, { status: 201 });
    }
  });

  await screen.findByRole("link", { name: "Atlas" });
  click(t("projectCreate"));
  const dialog = within(screen.getByRole("dialog", { name: t("projectCreate") }));

  fill(t("projectCreateTitle"), "LocalApp");
  click(t("projectMoreProperties"));
  fireEvent.click(dialog.getByRole("button", { name: t("projectLocalDirectory") }));
  await dialog.findByLabelText(t("projectInitialResourceLocalMachine"));

  fill(t("projectDirectoryPath"), "relative/path");
  submitCreate();
  expectFieldError(t("projectDirectoryPath"), t("projectInitialResourcePathInvalid"));
  expect(writes).toEqual([]);

  fill(t("projectDirectoryPath"), "/Users/alice/local-app");
  submitCreate();

  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/projects/proj-local"));
  expect(writes).toEqual([
    { path: projectsPath, method: "POST", body: { name: "LocalApp", workflow_id: "default" } },
    {
      path: "/api/projects/proj-local/resources",
      method: "POST",
      body: {
        kind: "local_directory",
        label: "local-app",
        ref: { machine_id: "mac-studio", path: "/Users/alice/local-app" },
      },
    },
  ]);
});

test("project creation surfaces a visible error alert when binding the optional initial resource fails", async () => {
  const created = { ...project, id: "proj-partial", name: "PartialApp", workflow_id: "default" };
  const { navigation } = mountProject(<ProjectsPage />, (path, method) => {
    if (path === projectsPath && method === "POST") return Response.json(created, { status: 201 });
    if (path === "/api/projects/proj-partial/resources" && method === "POST") {
      return Response.json({ error: { code: "validation", message: "invalid url" } }, { status: 422 });
    }
  });

  await screen.findByRole("link", { name: "Atlas" });
  click(t("projectCreate"));
  const dialog = within(screen.getByRole("dialog", { name: t("projectCreate") }));

  fill(t("projectCreateTitle"), "PartialApp");
  click(t("projectMoreProperties"));
  fireEvent.click(dialog.getByRole("button", { name: t("projectInitialResourceGit") }));
  fill(t("projectRepositoryUrl"), "https://github.com/acme/broken.git");
  submitCreate();

  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("PartialApp");
  expect(within(alert).getByRole("link", { name: t("projectOpenCreated") }).getAttribute("href"))
    .toBe("/acme-inc/projects/proj-partial");
  expect(navigation.push).not.toHaveBeenCalled();
});

test("private project deletion confirms the server's retained task and doc counts", async () => {
  const counts = { tasks: 2, docs: 3 };
  let attempts = 0;
  const { fetch, navigation } = mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === projectPath && method === "GET") return Response.json({ ...project, visibility: "private" });
    if (path === projectPath && method === "DELETE") {
      return ++attempts === 1
        ? Response.json({ error: { code: "project_visibility_ack_required", message: "Confirm access", details: counts } }, { status: 409 })
        : new Response(null, { status: 204 });
    }
  });
  await screen.findByRole("heading", { name: "Atlas" });
  click(t("projectRowActions"));
  fireEvent.click(screen.getByRole("menuitem", { name: t("projectDelete") }));
  const dialog = within(screen.getByRole("dialog"));
  fireEvent.click(dialog.getByRole("button", { name: t("projectConfirmDelete") }));
  await dialog.findByText(t("projectDeleteVisibilityWarning", counts));
  expect(navigation.push).not.toHaveBeenCalled();
  fireEvent.click(dialog.getByRole("button", { name: t("projectConfirmDelete") }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/projects"));
  const queries = fetch.mock.calls.filter(([, init]) => init?.method === "DELETE").map(([url]) => new URL(String(url)).search);
  expect(queries).toEqual(["", "?acknowledge_public_tasks=2&acknowledge_public_docs=3"]);
});

test("an archived project's task board offers no way to create issues", async () => {
  const archived = { ...project, archived_at: "2026-12-01T10:00:00Z", archived_by: "alice" };
  mountProject(projectWithBoard(), path => {
    if (path === projectPath) return Response.json(archived);
    if (path === "/api/issues") return Response.json({ issues: [], next_cursor: null });
  });

  const create = await screen.findByRole("button", { name: t("issueNew") });
  await waitFor(() => expect(create).toHaveProperty("disabled", true));
  const [before, after] = t("issueColumnQuickCreate", { name: "\u0000" }).split("\u0000") as [string, string];
  const quickCreate = screen.queryAllByRole("button").filter(button => {
    const name = button.getAttribute("aria-label") ?? "";
    return name.startsWith(before) && name.endsWith(after);
  });
  expect(quickCreate).toHaveLength(0);
});

test("the projects list remembers folder grouping when the page is opened again", async () => {
  const storage = createMemoryStorage();
  const folder = {
    id: "folder-1", workspace_id: workspace.id, name: "Events", position: 0, created_by: me.user.id,
    created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z",
  };
  const respond = (path: string) => path === "/api/project-folders" ? Response.json({ folders: [folder] }) : undefined;
  const page = () => <IssueViewProvider storage={storage}><ProjectsPage /></IssueViewProvider>;

  const first = mountProject(page(), respond);
  const toggle = await screen.findByRole("button", { name: t("projectGroupFolder") });
  expect(toggle.getAttribute("aria-pressed")).toBe("false");
  fireEvent.click(toggle);
  expect(toggle.getAttribute("aria-pressed")).toBe("true");
  first.unmount();

  mountProject(page(), respond);
  expect((await screen.findByRole("button", { name: t("projectGroupFolder") })).getAttribute("aria-pressed")).toBe("true");
});
