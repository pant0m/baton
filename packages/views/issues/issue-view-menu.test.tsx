import { applyRealtimeEvents, createMemoryStorage } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, onTestFinished, test, vi } from "vitest";
import { t } from "../i18n";
import { click, expectFieldError, fill, workspace } from "../test-support";
import { builtinIssueTypes, issue, mountIssues, project, filterPill, toggleFilter } from "./issue-test-support";
import { IssueBoard, IssuesPage } from "./issues-page";

const time = "2026-11-28T01:00:00Z";
type WireFilters = Partial<Record<"q" | "project_id" | "assignee" | "priority" | "label_id" | "type_key", string>> & {
  status_keys: string[]; hidden_columns: string[];
};
type WireView = ReturnType<typeof savedView>;

function savedView(id: string, fields: Partial<{
  name: string; project_id: string | null; layout: string; filters: Partial<WireFilters>; unavailable_filters: string[];
  shared: boolean; mine: boolean; owner: { id: string; name: string };
}> = {}) {
  return {
    id, name: id, project_id: null as string | null, layout: "board", unavailable_filters: [] as string[], shared: false,
    owner: { id: "alice", name: "Alice" }, mine: true, created_at: time, updated_at: time, ...fields,
    filters: { status_keys: [], hidden_columns: ["cancelled"], ...fields.filters } as WireFilters,
  };
}

/** A small in-memory stand-in for /api/issue-views. */
function viewServer(initial: WireView[]) {
  let rows = initial;
  let created = 0;
  return {
    rows: () => rows,
    respond(url: URL, method: string, body: unknown) {
      const [, , resource, id] = url.pathname.split("/");
      if (resource !== "issue-views") return undefined;
      const input = (body ?? {}) as Partial<WireView>;
      if (method === "GET" && !id) {
        return Response.json({ views: rows.filter(row => row.project_id === url.searchParams.get("project_id")) });
      }
      if (method === "POST") {
        if (rows.some(row => row.mine && row.project_id === (input.project_id ?? null) &&
          row.name.toLowerCase() === input.name?.toLowerCase())) {
          return Response.json({ error: { code: "issue_view_name_taken", message: "taken", field: "name" } }, { status: 409 });
        }
        const row = savedView(`new-${++created}`, { ...input, filters: input.filters });
        rows = [...rows, row];
        return Response.json(row, { status: 201 });
      }
      const row = rows.find(candidate => candidate.id === id);
      if (!row) return Response.json({ error: { code: "not_found", message: "not found" } }, { status: 404 });
      if (method === "PATCH") Object.assign(row, input);
      if (method === "DELETE") {
        rows = rows.filter(candidate => candidate !== row);
        return new Response(null, { status: 204 });
      }
      return Response.json(row);
    },
  };
}

const triage = () => savedView("mine-1", { name: "Triage", layout: "list", filters: { priority: "high", hidden_columns: ["done"] } });
const team = () => savedView("shared-1", {
  name: "Team", shared: true, mine: false, owner: { id: "bob", name: "Bob" }, filters: { assignee: "none" },
});
const sprint = () => savedView("project-1", { name: "Sprint", project_id: project.id, filters: { priority: "low" } });
const issues = [issue(1, "todo", { priority: "high", assignee: { type: "member", id: "alice" } }), issue(2), issue(3, "done", { priority: "high" })];

const trigger = (name = t("viewMenu")) => screen.findByRole("button", { name });
const active = (name: string) => trigger(t("viewMenuActive", { name }));
const modified = (name: string) => trigger(t("viewMenuModified", { name }));

async function openMenu(name?: string) {
  fireEvent.click(await trigger(name));
  return within(screen.getByRole("menu"));
}

async function choose(view: string) {
  fireEvent.click((await openMenu()).getByRole("menuitemradio", { name: view }));
}

const columnNames = () => screen.getAllByRole("region").filter(region => within(region).queryByRole("list"))
  .map(region => within(region).getByRole("heading").textContent);

test("the view menu groups my views and shared views, and choosing one applies layout, filters and hidden columns", async () => {
  const server = viewServer([triage(), team(), sprint()]);
  const { reads, writes } = mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  const menu = await openMenu();
  await waitFor(() => expect(menu.getAllByRole("menuitemradio").map(item => item.textContent))
    .toEqual(["Triage", t("viewSharedBy", { name: "Team", owner: "Bob" })]));
  expect(menu.getByText(t("viewMine"))).toBeTruthy();
  expect(menu.getByText(t("viewShared"))).toBeTruthy();
  // A project page view never shows up on the issues page.
  expect(menu.queryByText("Sprint")).toBeNull();
  expect(reads.filter(url => url.pathname === "/api/issue-views").map(url => url.search)).toEqual([""]);
  expect(menu.getByRole("menuitem", { name: t("viewSave") })).toBeTruthy();
  expect(menu.queryByRole("menuitem", { name: t("viewUpdate") })).toBeNull();

  fireEvent.click(menu.getByRole("menuitemradio", { name: "Triage" }));
  expect(await active("Triage")).toBeTruthy();
  expect(screen.queryByRole("menu")).toBeNull();
  expect(screen.getByRole("button", { name: t("issueListView") }).getAttribute("aria-pressed")).toBe("true");
  expect(filterPill("issueFilterFacetPriority", t("issuePriorityHigh"))).toBeTruthy();
  await waitFor(() => expect(screen.queryByRole("link", { name: "Task 2" })).toBeNull());
  expect(await screen.findByRole("link", { name: "Task 1" })).toBeTruthy();
  expect(columnNames()).toEqual([t("statusTodo"), "Review", t("statusCancelled")]);
  expect((await openMenu(t("viewMenuActive", { name: "Triage" })))
    .getByRole("menuitemradio", { name: "Triage", checked: true })).toBeTruthy();
  // A view holds conditions only: opening one reads issues through the normal list and writes nothing.
  expect(writes).toEqual([]);
  expect(reads.every(url => url.pathname !== "/api/issue-views/mine-1")).toBe(true);
});

test("a project page lists and saves only its own views", async () => {
  const server = viewServer([triage(), sprint()]);
  const { reads, writes } = mountIssues(<IssueBoard projectId={project.id} />, {
    issues: [issue(1, "todo", { project_id: project.id })], respond: server.respond,
  });
  await screen.findByRole("link", { name: "Task 1" });
  const menu = await openMenu();
  await waitFor(() => expect(menu.getAllByRole("menuitemradio").map(item => item.textContent)).toEqual(["Sprint"]));
  expect(reads.filter(url => url.pathname === "/api/issue-views").map(url => url.search)).toEqual([`?project_id=${project.id}`]);
  fireEvent.click(menu.getByRole("menuitem", { name: t("viewSave") }));
  // The same name is free here because the other "Triage" belongs to the issues page.
  fill(t("viewName"), "Triage");
  click(t("save"));
  expect(await active("Triage")).toBeTruthy();
  expect(writes).toEqual([{
    path: "/api/issue-views", method: "POST",
    body: { name: "Triage", project_id: project.id, shared: false, layout: "board", filters: { status_keys: [], hidden_columns: ["cancelled"] } },
  }]);
});

test("saving the current view validates the name, shows a name conflict on the field and selects the new view", async () => {
  const server = viewServer([triage()]);
  const { writes } = mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await toggleFilter("issueFilterFacetPriority", t("issuePriorityHigh"));
  fireEvent.click((await openMenu()).getByRole("menuitem", { name: t("viewSave") }));
  const dialog = within(screen.getByRole("dialog", { name: t("viewSaveTitle") }));
  click(t("save"));
  expectFieldError(t("viewName"), t("viewNameRequired"));
  expect(writes).toEqual([]);

  fill(t("viewName"), "triage");
  click(t("save"));
  await waitFor(() => expectFieldError(t("viewName"), t("viewNameTaken")));
  expect(screen.getByRole("dialog", { name: t("viewSaveTitle") })).toBeTruthy();

  fill(t("viewName"), "  High priority ");
  fireEvent.click(dialog.getByRole("checkbox", { name: t("viewShare") }));
  click(t("save"));
  expect(await active("High priority")).toBeTruthy();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes.at(-1)).toEqual({
    path: "/api/issue-views", method: "POST",
    body: { name: "High priority", shared: true, layout: "board", filters: { priority: "high", status_keys: [], hidden_columns: ["cancelled"] } },
  });
  expect((await openMenu(t("viewMenuActive", { name: "High priority" })))
    .getByRole("menuitemradio", { name: "High priority", checked: true })).toBeTruthy();
});

test("editing filters marks the view as modified, and only 更新视图 changes the stored view", async () => {
  const server = viewServer([triage()]);
  const { writes } = mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose("Triage");
  let menu = await openMenu(t("viewMenuActive", { name: "Triage" }));
  expect(menu.getByRole("menuitem", { name: t("viewUpdate") })).toHaveProperty("disabled", true);
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

  await toggleFilter("issueFilterFacetAssignee", t("issueUnassigned"));
  click(t("issueBoardView"));
  expect(await modified("Triage")).toBeTruthy();
  expect(writes).toEqual([]);
  expect(server.rows()[0]?.filters).toEqual({ priority: "high", status_keys: [], hidden_columns: ["done"] });

  menu = await openMenu(t("viewMenuModified", { name: "Triage" }));
  fireEvent.click(menu.getByRole("menuitem", { name: t("viewUpdate") }));
  expect(await active("Triage")).toBeTruthy();
  expect(writes).toEqual([{
    path: "/api/issue-views/mine-1", method: "PATCH",
    body: { layout: "board", filters: { assignee: "none", priority: "high", status_keys: [], hidden_columns: ["done"] } },
  }]);
  expect(await screen.findByText(t("viewUpdated", { name: "Triage" }))).toBeTruthy();

  // Choosing the selected view again discards later edits.
  fireEvent.click(filterPill("issueFilterFacetPriority", t("issuePriorityHigh"))!);
  expect(await modified("Triage")).toBeTruthy();
  fireEvent.click((await openMenu(t("viewMenuModified", { name: "Triage" }))).getByRole("menuitemradio", { name: "Triage" }));
  expect(await active("Triage")).toBeTruthy();
  expect(filterPill("issueFilterFacetPriority", t("issuePriorityHigh"))).toBeTruthy();
  expect(writes).toHaveLength(1);
});

test("a shared view of another member is read-only and can be saved as my own", async () => {
  const server = viewServer([team()]);
  const { writes } = mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose(t("viewSharedBy", { name: "Team", owner: "Bob" }));
  expect(await active("Team")).toBeTruthy();
  expect(filterPill("issueFilterFacetAssignee", t("issueUnassigned"))).toBeTruthy();
  await toggleFilter("issueFilterFacetPriority", t("issuePriorityHigh"));
  const menu = await openMenu(t("viewMenuModified", { name: "Team" }));
  for (const name of ["viewUpdate", "viewRename", "viewDelete"] as const) {
    expect(menu.queryByRole("menuitem", { name: t(name) })).toBeNull();
  }
  expect(menu.queryByRole("menuitemcheckbox", { name: t("viewShare") })).toBeNull();
  expect(menu.getByRole("menuitem", { name: t("viewCopyLink") })).toBeTruthy();
  fireEvent.click(menu.getByRole("menuitem", { name: t("viewSaveAsMine") }));
  fill(t("viewName"), "My team view");
  click(t("save"));
  expect(await active("My team view")).toBeTruthy();
  expect(writes).toEqual([{
    path: "/api/issue-views", method: "POST",
    body: { name: "My team view", shared: false, layout: "board", filters: { assignee: "none", priority: "high", status_keys: [], hidden_columns: ["cancelled"] } },
  }]);
  expect(server.rows()[0]?.filters).toEqual({ assignee: "none", status_keys: [], hidden_columns: ["cancelled"] });
});

test("the owner can rename, share, copy the link of and delete the selected view", async () => {
  let loadState!: () => void;
  const ready = new Promise<void>(resolve => { loadState = resolve; });
  vi.stubGlobal("batonDesktop", {
    getState: async () => { await ready; return { serverUrl: "https://public.test/", daemon: { status: "stopped" } }; },
    subscribe: () => () => {},
  });
  onTestFinished(() => { vi.unstubAllGlobals(); });
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  const server = viewServer([triage()]);
  const { writes } = mountIssues(<IssuesPage />, {
    issues, respond: server.respond, navigation: { pathname: "/acme-inc/issues" },
  });
  await screen.findByRole("link", { name: "Task 2" });
  await choose("Triage");
  const menuFor = (name: string) => openMenu(t("viewMenuActive", { name }));

  fireEvent.click((await menuFor("Triage")).getByRole("menuitem", { name: t("viewRename") }));
  const rename = screen.getByRole("dialog", { name: t("viewRenameTitle") });
  expect(within(rename).getByLabelText(t("viewName"))).toHaveProperty("value", "Triage");
  fill(t("viewName"), "Urgent triage");
  click(t("save"));
  expect(await active("Urgent triage")).toBeTruthy();
  expect(writes.at(-1)).toEqual({ path: "/api/issue-views/mine-1", method: "PATCH", body: { name: "Urgent triage" } });

  let menu = await menuFor("Urgent triage");
  expect(menu.getByRole("menuitem", { name: t("viewCopyLink") })).toHaveProperty("disabled", true);
  loadState();
  await waitFor(() => expect(menu.getByRole("menuitem", { name: t("viewCopyLink") })).toHaveProperty("disabled", false));
  fireEvent.click(menu.getByRole("menuitem", { name: t("viewCopyLink") }));
  const url = "https://public.test/acme-inc/issues?view=mine-1";
  expect(writeText).toHaveBeenLastCalledWith(url);
  expect(await screen.findByText(t("viewLinkCopiedPrivate", { name: "Urgent triage" }))).toBeTruthy();

  menu = await menuFor("Urgent triage");
  fireEvent.click(menu.getByRole("menuitemcheckbox", { name: t("viewShare"), checked: false }));
  expect(await menu.findByRole("menuitemcheckbox", { name: t("viewShare"), checked: true })).toBeTruthy();
  expect(writes.at(-1)).toEqual({ path: "/api/issue-views/mine-1", method: "PATCH", body: { shared: true } });
  fireEvent.click(menu.getByRole("menuitem", { name: t("viewCopyLink") }));
  expect(await screen.findByText(t("viewLinkCopied", { name: "Urgent triage" }))).toBeTruthy();

  fireEvent.click((await menuFor("Urgent triage")).getByRole("menuitem", { name: t("viewDelete") }));
  const confirm = within(screen.getByRole("dialog", { name: t("viewDeleteTitle") }));
  expect(confirm.getByText(t("viewDeleteConfirm", { name: "Urgent triage" }))).toBeTruthy();
  fireEvent.click(confirm.getByRole("button", { name: t("viewDeleteTitle") }));
  expect(await trigger()).toBeTruthy();
  expect(writes.at(-1)).toEqual({ path: "/api/issue-views/mine-1", method: "DELETE", body: undefined });
  // Deleting the view keeps what is on screen.
  expect(filterPill("issueFilterFacetPriority", t("issuePriorityHigh"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("issueListView") }).getAttribute("aria-pressed")).toBe("true");
});

test("a view link applies the view on the issues page and is then removed from the address", async () => {
  const server = viewServer([triage(), team()]);
  const { reads, writes, navigation } = mountIssues(<IssuesPage />, {
    issues, respond: server.respond, navigation: { pathname: "/acme-inc/issues", search: "?view=shared-1&from=chat" },
  });
  expect(await active("Team")).toBeTruthy();
  expect(filterPill("issueFilterFacetAssignee", t("issueUnassigned"))).toBeTruthy();
  await waitFor(() => expect(screen.queryByRole("link", { name: "Task 1" })).toBeNull());
  expect(await screen.findByRole("link", { name: "Task 2" })).toBeTruthy();
  expect(reads.some(url => url.pathname === "/api/issue-views/shared-1")).toBe(true);
  expect(navigation.replace).toHaveBeenCalledWith("/acme-inc/issues?from=chat");
  expect(writes).toEqual([]);
  expect(screen.queryByText(t("viewUnavailable"))).toBeNull();
});

test("a view link applies a project view on its project page and nowhere else", async () => {
  const storage = createMemoryStorage();
  const server = viewServer([triage(), sprint()]);
  const path = `/acme-inc/projects/${project.id}`;
  const first = mountIssues(<IssueBoard projectId={project.id} />, {
    storage, issues: [issue(1, "todo", { project_id: project.id })], respond: server.respond,
    navigation: { pathname: path, search: "?view=project-1" },
  });
  expect(await active("Sprint")).toBeTruthy();
  expect(filterPill("issueFilterFacetPriority", t("issuePriorityLow"))).toBeTruthy();
  expect(first.navigation.replace).toHaveBeenCalledWith(path);
  first.unmount();

  // An issues page view opened on a project page is not available there, and the page keeps its own filters.
  const second = mountIssues(<IssueBoard projectId={project.id} />, {
    storage, issues: [issue(1, "todo", { project_id: project.id })], respond: server.respond,
    navigation: { pathname: path, search: "?view=mine-1" },
  });
  expect(await screen.findByText(t("viewUnavailable"))).toBeTruthy();
  expect(await active("Sprint")).toBeTruthy();
  expect(filterPill("issueFilterFacetPriority", t("issuePriorityLow"))).toBeTruthy();
  expect(second.navigation.replace).toHaveBeenCalledWith(path);
});

test("a link to a missing or unshared view shows a notice and the page's own filters", async () => {
  const storage = createMemoryStorage();
  const server = viewServer([triage()]);
  const first = mountIssues(<IssuesPage />, { storage, issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await toggleFilter("issueFilterFacetPriority", t("issuePriorityHigh"));
  first.unmount();

  const { writes, navigation } = mountIssues(<IssuesPage />, {
    storage, issues, respond: server.respond, navigation: { pathname: "/acme-inc/issues", search: "?view=gone" },
  });
  const notice = await screen.findByText(t("viewUnavailable"));
  expect(notice.closest("[role=alert]")).toBeTruthy();
  expect(await trigger()).toBeTruthy();
  expect(filterPill("issueFilterFacetPriority", t("issuePriorityHigh"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("issueBoardView") }).getAttribute("aria-pressed")).toBe("true");
  expect(await screen.findByRole("link", { name: "Task 1" })).toBeTruthy();
  expect(navigation.replace).toHaveBeenCalledWith("/acme-inc/issues");
  expect(writes).toEqual([]);
  fireEvent.click(within(notice.closest("[role=alert]") as HTMLElement).getByRole("button", { name: t("close") }));
  expect(screen.queryByText(t("viewUnavailable"))).toBeNull();
});

test("conditions that point at deleted records are named when the view opens", async () => {
  const server = viewServer([savedView("stale", { name: "Stale", unavailable_filters: ["label_id", "status_keys"], filters: { q: "login" } })]);
  mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose("Stale");
  expect(await active("Stale")).toBeTruthy();
  const items = [t("viewStaleLabel"), t("viewStaleStatus")].join(t("viewStaleSeparator"));
  expect(await screen.findByText(t("viewStaleFilters", { name: "Stale", items }))).toBeTruthy();
  expect(screen.getByLabelText(t("issueSearch"))).toHaveProperty("value", "login");
});

test("the selected view survives a reload, and is dropped once it is no longer available", async () => {
  const storage = createMemoryStorage();
  const server = viewServer([team()]);
  const first = mountIssues(<IssuesPage />, { storage, issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose(t("viewSharedBy", { name: "Team", owner: "Bob" }));
  expect(await active("Team")).toBeTruthy();
  first.unmount();

  const second = mountIssues(<IssuesPage />, { storage, issues, respond: server.respond });
  expect(await active("Team")).toBeTruthy();
  second.unmount();

  // The owner stopped sharing: the name goes away, the filters this browser remembers stay.
  const third = mountIssues(<IssuesPage />, { storage, issues, respond: viewServer([]).respond });
  await screen.findByRole("link", { name: "Task 2" });
  await waitFor(() => expect(storage.getItem("baton.issue-view.one.alice")).not.toContain("shared-1"));
  expect(await trigger()).toBeTruthy();
  expect(filterPill("issueFilterFacetAssignee", t("issueUnassigned"))).toBeTruthy();
  third.unmount();
  mountIssues(<IssuesPage />, { storage, issues, respond: viewServer([team()]).respond });
  await screen.findByRole("link", { name: "Task 2" });
  expect(await trigger()).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("viewMenuActive", { name: "Team" }) })).toBeNull();
});

test("reconciles the active view when server type_key changes while clean, and preserves dirty user edits", async () => {
  let currentTypes = [...builtinIssueTypes];
  const bugView = savedView("type-view", { name: "Bugs", filters: { type_key: "bug" } });
  const server = viewServer([bugView]);
  const { client } = mountIssues(<IssuesPage />, {
    issues: [
      issue(1, "todo", { issue_type_key: "bug", title: "Bug card" }),
      issue(2, "todo", { issue_type_key: "task", title: "Task card" }),
    ],
    respond: (url, method, body) => {
      if (url.pathname === "/api/issue-types") return Response.json({ issue_types: currentTypes });
      return server.respond(url, method, body);
    },
  });

  await screen.findByRole("link", { name: "Bug card" });
  await choose("Bugs");
  expect(await active("Bugs")).toBeTruthy();
  expect(filterPill("issueTypeFieldLabel", builtinIssueTypes[1]!.name)).toBeTruthy();

  // Server renames/clears type_key on the saved view when the issue type is deleted while the user has no dirty edits.
  currentTypes = [builtinIssueTypes[0]!];
  delete bugView.filters.type_key;
  act(() => {
    applyRealtimeEvents(client, workspace.id, [{
      type: "issue_type:changed",
      workspace_id: workspace.id,
      actor: null,
      payload: {},
    }]);
  });

  await waitFor(() => expect(filterPill("issueTypeFieldLabel", builtinIssueTypes[1]!.name)).toBeNull());
  expect(await active("Bugs")).toBeTruthy();

  // Now user makes a local dirty edit (priority = "high"); a subsequent server change to the view must NOT clobber it.
  await toggleFilter("issueFilterFacetPriority", t("issuePriorityHigh"));
  expect(await modified("Bugs")).toBeTruthy();
  bugView.filters.q = "server-query";
  act(() => {
    applyRealtimeEvents(client, workspace.id, [{
      type: "issue_view:changed",
      workspace_id: workspace.id,
      actor: null,
      payload: {},
    }]);
  });

  await waitFor(() => expect(filterPill("issueFilterFacetPriority", t("issuePriorityHigh"))).toBeTruthy());
  expect((screen.getByLabelText(t("issueSearch")) as HTMLInputElement).value).toBe("");
});

test("workspace views show their name in the heading, support pin toggle without saving dirty edits, exit to all issues, and link to all views", async () => {
  const server = viewServer([triage()]);
  const { writes, navigation } = mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose("Triage");
  expect(await screen.findByRole("heading", { level: 1, name: "Triage" })).toBeTruthy();

  // Dirty local filter edit does not get committed when toggling pin.
  await toggleFilter("issueFilterFacetAssignee", t("issueUnassigned"));
  expect(await modified("Triage")).toBeTruthy();

  const menu = await openMenu(t("viewMenuModified", { name: "Triage" }));
  fireEvent.click(menu.getByRole("menuitemcheckbox", { name: t("viewsPinToggle"), checked: false }));
  await waitFor(() => expect(writes.at(-1)).toEqual({
    path: "/api/issue-views/mine-1",
    method: "PATCH",
    body: {
      layout: "list",
      filters: { priority: "high", pinned: true, status_keys: [], hidden_columns: ["done"] },
    },
  }));
  fireEvent.click(menu.getByRole("menuitem", { name: t("viewsManageAll") }));
  expect(navigation.push).toHaveBeenCalledWith("/acme-inc/views");

  fireEvent.click(screen.getByRole("button", { name: t("issuePresetExit") }));
  expect(await screen.findByRole("heading", { level: 1, name: t("issues") })).toBeTruthy();
  expect(filterPill("issueFilterFacetPriority", t("issuePriorityHigh"))).toBeNull();
});
