import { createMemoryStorage } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { formatViews, tViews } from "../i18n/zh-views";
import { click, expectFieldError, fill } from "../test-support";
import { issue, mountIssues, project } from "./issue-test-support";
import { IssueBoard, IssuesPage } from "./issues-page";

const time = "2026-11-28T01:00:00Z";
type WireFilters = Partial<Record<"q" | "project_id" | "assignee" | "priority" | "label_id", string>> & {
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

const trigger = (name = tViews("viewMenu")) => screen.findByRole("button", { name });
const active = (name: string) => trigger(formatViews("viewMenuActive", { name }));
const modified = (name: string) => trigger(formatViews("viewMenuModified", { name }));

async function openMenu(name?: string) {
  fireEvent.click(await trigger(name));
  return within(screen.getByRole("menu"));
}

async function choose(view: string) {
  fireEvent.click((await openMenu()).getByRole("menuitemradio", { name: view }));
}

const columnNames = () => screen.getAllByRole("region").filter(region => within(region).queryByRole("list"))
  .map(region => within(region).getByRole("heading").textContent);
const value = (label: string) => (screen.getByLabelText(label, { exact: true }) as HTMLSelectElement).value;

test("the view menu groups my views and shared views, and choosing one applies layout, filters and hidden columns", async () => {
  const server = viewServer([triage(), team(), sprint()]);
  const { reads, writes } = mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  const menu = await openMenu();
  await waitFor(() => expect(menu.getAllByRole("menuitemradio").map(item => item.textContent))
    .toEqual(["Triage", formatViews("viewSharedBy", { name: "Team", owner: "Bob" })]));
  expect(menu.getByText(tViews("viewMine"))).toBeTruthy();
  expect(menu.getByText(tViews("viewShared"))).toBeTruthy();
  // A project page view never shows up on the issues page.
  expect(menu.queryByText("Sprint")).toBeNull();
  expect(reads.filter(url => url.pathname === "/api/issue-views").map(url => url.search)).toEqual([""]);
  expect(menu.getByRole("menuitem", { name: tViews("viewSave") })).toBeTruthy();
  expect(menu.queryByRole("menuitem", { name: tViews("viewUpdate") })).toBeNull();

  fireEvent.click(menu.getByRole("menuitemradio", { name: "Triage" }));
  expect(await active("Triage")).toBeTruthy();
  expect(screen.queryByRole("menu")).toBeNull();
  expect(screen.getByRole("button", { name: t("issueListView") }).getAttribute("aria-pressed")).toBe("true");
  expect(value(t("issuePriority"))).toBe("high");
  await waitFor(() => expect(screen.queryByRole("link", { name: "Task 2" })).toBeNull());
  expect(await screen.findByRole("link", { name: "Task 1" })).toBeTruthy();
  expect(columnNames()).toEqual([t("statusTodo"), "Review", t("statusCancelled")]);
  expect((await openMenu(formatViews("viewMenuActive", { name: "Triage" })))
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
  fireEvent.click(menu.getByRole("menuitem", { name: tViews("viewSave") }));
  // The same name is free here because the other "Triage" belongs to the issues page.
  fill(tViews("viewName"), "Triage");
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
  fill(t("issuePriority"), "high");
  fireEvent.click((await openMenu()).getByRole("menuitem", { name: tViews("viewSave") }));
  const dialog = within(screen.getByRole("dialog", { name: tViews("viewSaveTitle") }));
  click(t("save"));
  expectFieldError(tViews("viewName"), tViews("viewNameRequired"));
  expect(writes).toEqual([]);

  fill(tViews("viewName"), "triage");
  click(t("save"));
  await waitFor(() => expectFieldError(tViews("viewName"), tViews("viewNameTaken")));
  expect(screen.getByRole("dialog", { name: tViews("viewSaveTitle") })).toBeTruthy();

  fill(tViews("viewName"), "  High priority ");
  fireEvent.click(dialog.getByRole("checkbox", { name: tViews("viewShare") }));
  click(t("save"));
  expect(await active("High priority")).toBeTruthy();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes.at(-1)).toEqual({
    path: "/api/issue-views", method: "POST",
    body: { name: "High priority", shared: true, layout: "board", filters: { priority: "high", status_keys: [], hidden_columns: ["cancelled"] } },
  });
  expect((await openMenu(formatViews("viewMenuActive", { name: "High priority" })))
    .getByRole("menuitemradio", { name: "High priority", checked: true })).toBeTruthy();
});

test("editing filters marks the view as modified, and only 更新视图 changes the stored view", async () => {
  const server = viewServer([triage()]);
  const { writes } = mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose("Triage");
  let menu = await openMenu(formatViews("viewMenuActive", { name: "Triage" }));
  expect(menu.getByRole("menuitem", { name: tViews("viewUpdate") })).toHaveProperty("disabled", true);
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });

  fill(t("issueAssignee"), "none");
  click(t("issueBoardView"));
  expect(await modified("Triage")).toBeTruthy();
  expect(writes).toEqual([]);
  expect(server.rows()[0]?.filters).toEqual({ priority: "high", status_keys: [], hidden_columns: ["done"] });

  menu = await openMenu(formatViews("viewMenuModified", { name: "Triage" }));
  fireEvent.click(menu.getByRole("menuitem", { name: tViews("viewUpdate") }));
  expect(await active("Triage")).toBeTruthy();
  expect(writes).toEqual([{
    path: "/api/issue-views/mine-1", method: "PATCH",
    body: { layout: "board", filters: { assignee: "none", priority: "high", status_keys: [], hidden_columns: ["done"] } },
  }]);
  expect(await screen.findByText(formatViews("viewUpdated", { name: "Triage" }))).toBeTruthy();

  // Choosing the selected view again discards later edits.
  fill(t("issuePriority"), "");
  expect(await modified("Triage")).toBeTruthy();
  fireEvent.click((await openMenu(formatViews("viewMenuModified", { name: "Triage" }))).getByRole("menuitemradio", { name: "Triage" }));
  expect(await active("Triage")).toBeTruthy();
  expect(value(t("issuePriority"))).toBe("high");
  expect(writes).toHaveLength(1);
});

test("a shared view of another member is read-only and can be saved as my own", async () => {
  const server = viewServer([team()]);
  const { writes } = mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose(formatViews("viewSharedBy", { name: "Team", owner: "Bob" }));
  expect(await active("Team")).toBeTruthy();
  expect(value(t("issueAssignee"))).toBe("none");
  fill(t("issuePriority"), "high");
  const menu = await openMenu(formatViews("viewMenuModified", { name: "Team" }));
  for (const name of ["viewUpdate", "viewRename", "viewDelete"] as const) {
    expect(menu.queryByRole("menuitem", { name: tViews(name) })).toBeNull();
  }
  expect(menu.queryByRole("menuitemcheckbox", { name: tViews("viewShare") })).toBeNull();
  expect(menu.getByRole("menuitem", { name: tViews("viewCopyLink") })).toBeTruthy();
  fireEvent.click(menu.getByRole("menuitem", { name: tViews("viewSaveAsMine") }));
  fill(tViews("viewName"), "My team view");
  click(t("save"));
  expect(await active("My team view")).toBeTruthy();
  expect(writes).toEqual([{
    path: "/api/issue-views", method: "POST",
    body: { name: "My team view", shared: false, layout: "board", filters: { assignee: "none", priority: "high", status_keys: [], hidden_columns: ["cancelled"] } },
  }]);
  expect(server.rows()[0]?.filters).toEqual({ assignee: "none", status_keys: [], hidden_columns: ["cancelled"] });
});

test("the owner can rename, share, copy the link of and delete the selected view", async () => {
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  const server = viewServer([triage()]);
  const { writes } = mountIssues(<IssuesPage />, {
    issues, respond: server.respond, navigation: { pathname: "/acme-inc/issues" },
  });
  await screen.findByRole("link", { name: "Task 2" });
  await choose("Triage");
  const menuFor = (name: string) => openMenu(formatViews("viewMenuActive", { name }));

  fireEvent.click((await menuFor("Triage")).getByRole("menuitem", { name: tViews("viewRename") }));
  const rename = screen.getByRole("dialog", { name: tViews("viewRenameTitle") });
  expect(within(rename).getByLabelText(tViews("viewName"))).toHaveProperty("value", "Triage");
  fill(tViews("viewName"), "Urgent triage");
  click(t("save"));
  expect(await active("Urgent triage")).toBeTruthy();
  expect(writes.at(-1)).toEqual({ path: "/api/issue-views/mine-1", method: "PATCH", body: { name: "Urgent triage" } });

  let menu = await menuFor("Urgent triage");
  fireEvent.click(menu.getByRole("menuitem", { name: tViews("viewCopyLink") }));
  const url = `${window.location.origin}/acme-inc/issues?view=mine-1`;
  expect(writeText).toHaveBeenLastCalledWith(url);
  expect(await screen.findByText(formatViews("viewLinkCopiedPrivate", { name: "Urgent triage" }))).toBeTruthy();

  menu = await menuFor("Urgent triage");
  fireEvent.click(menu.getByRole("menuitemcheckbox", { name: tViews("viewShare"), checked: false }));
  expect(await menu.findByRole("menuitemcheckbox", { name: tViews("viewShare"), checked: true })).toBeTruthy();
  expect(writes.at(-1)).toEqual({ path: "/api/issue-views/mine-1", method: "PATCH", body: { shared: true } });
  fireEvent.click(menu.getByRole("menuitem", { name: tViews("viewCopyLink") }));
  expect(await screen.findByText(formatViews("viewLinkCopied", { name: "Urgent triage" }))).toBeTruthy();

  fireEvent.click((await menuFor("Urgent triage")).getByRole("menuitem", { name: tViews("viewDelete") }));
  const confirm = within(screen.getByRole("dialog", { name: tViews("viewDeleteTitle") }));
  expect(confirm.getByText(formatViews("viewDeleteConfirm", { name: "Urgent triage" }))).toBeTruthy();
  fireEvent.click(confirm.getByRole("button", { name: tViews("viewDeleteTitle") }));
  expect(await trigger()).toBeTruthy();
  expect(writes.at(-1)).toEqual({ path: "/api/issue-views/mine-1", method: "DELETE", body: undefined });
  // Deleting the view keeps what is on screen.
  expect(value(t("issuePriority"))).toBe("high");
  expect(screen.getByRole("button", { name: t("issueListView") }).getAttribute("aria-pressed")).toBe("true");
});

test("a view link applies the view on the issues page and is then removed from the address", async () => {
  const server = viewServer([triage(), team()]);
  const { reads, writes, navigation } = mountIssues(<IssuesPage />, {
    issues, respond: server.respond, navigation: { pathname: "/acme-inc/issues", search: "?view=shared-1&from=chat" },
  });
  expect(await active("Team")).toBeTruthy();
  expect(value(t("issueAssignee"))).toBe("none");
  await waitFor(() => expect(screen.queryByRole("link", { name: "Task 1" })).toBeNull());
  expect(await screen.findByRole("link", { name: "Task 2" })).toBeTruthy();
  expect(reads.some(url => url.pathname === "/api/issue-views/shared-1")).toBe(true);
  expect(navigation.replace).toHaveBeenCalledWith("/acme-inc/issues?from=chat");
  expect(writes).toEqual([]);
  expect(screen.queryByText(tViews("viewUnavailable"))).toBeNull();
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
  expect(value(t("issuePriority"))).toBe("low");
  expect(first.navigation.replace).toHaveBeenCalledWith(path);
  first.unmount();

  // An issues page view opened on a project page is not available there, and the page keeps its own filters.
  const second = mountIssues(<IssueBoard projectId={project.id} />, {
    storage, issues: [issue(1, "todo", { project_id: project.id })], respond: server.respond,
    navigation: { pathname: path, search: "?view=mine-1" },
  });
  expect(await screen.findByText(tViews("viewUnavailable"))).toBeTruthy();
  expect(await active("Sprint")).toBeTruthy();
  expect(value(t("issuePriority"))).toBe("low");
  expect(second.navigation.replace).toHaveBeenCalledWith(path);
});

test("a link to a missing or unshared view shows a notice and the page's own filters", async () => {
  const storage = createMemoryStorage();
  const server = viewServer([triage()]);
  const first = mountIssues(<IssuesPage />, { storage, issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  fill(t("issuePriority"), "high");
  first.unmount();

  const { writes, navigation } = mountIssues(<IssuesPage />, {
    storage, issues, respond: server.respond, navigation: { pathname: "/acme-inc/issues", search: "?view=gone" },
  });
  const notice = await screen.findByText(tViews("viewUnavailable"));
  expect(notice.closest("[role=alert]")).toBeTruthy();
  expect(await trigger()).toBeTruthy();
  expect(value(t("issuePriority"))).toBe("high");
  expect(screen.getByRole("button", { name: t("issueBoardView") }).getAttribute("aria-pressed")).toBe("true");
  expect(await screen.findByRole("link", { name: "Task 1" })).toBeTruthy();
  expect(navigation.replace).toHaveBeenCalledWith("/acme-inc/issues");
  expect(writes).toEqual([]);
  fireEvent.click(within(notice.closest("[role=alert]") as HTMLElement).getByRole("button", { name: t("close") }));
  expect(screen.queryByText(tViews("viewUnavailable"))).toBeNull();
});

test("conditions that point at deleted records are named when the view opens", async () => {
  const server = viewServer([savedView("stale", { name: "Stale", unavailable_filters: ["label_id", "status_keys"], filters: { q: "login" } })]);
  mountIssues(<IssuesPage />, { issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose("Stale");
  expect(await active("Stale")).toBeTruthy();
  const items = [tViews("viewStaleLabel"), tViews("viewStaleStatus")].join(tViews("viewStaleSeparator"));
  expect(await screen.findByText(formatViews("viewStaleFilters", { name: "Stale", items }))).toBeTruthy();
  expect(screen.getByLabelText(t("issueSearch"))).toHaveProperty("value", "login");
});

test("the selected view survives a reload, and is dropped once it is no longer available", async () => {
  const storage = createMemoryStorage();
  const server = viewServer([team()]);
  const first = mountIssues(<IssuesPage />, { storage, issues, respond: server.respond });
  await screen.findByRole("link", { name: "Task 2" });
  await choose(formatViews("viewSharedBy", { name: "Team", owner: "Bob" }));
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
  expect(value(t("issueAssignee"))).toBe("none");
  third.unmount();
  mountIssues(<IssuesPage />, { storage, issues, respond: viewServer([team()]).respond });
  await screen.findByRole("link", { name: "Task 2" });
  expect(await trigger()).toBeTruthy();
  expect(screen.queryByRole("button", { name: formatViews("viewMenuActive", { name: "Team" }) })).toBeNull();
});
