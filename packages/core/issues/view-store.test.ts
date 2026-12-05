import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { createIssueViewStore, DEFAULT_PROJECT_LIST_DISPLAY } from "./view-store";

test("new card defaults apply to implicit and legacy defaults while explicit selections persist", () => {
  const storage = createMemoryStorage();
  storage.setItem("baton.issue-view.one.owner", JSON.stringify({
    state: { cardProperties: ["priority", "assignee", "labels", "subtasks", "pr"] }, version: 0,
  }));
  const store = createIssueViewStore(storage, "one", "owner");
  expect(store.getState().cardProperties).toEqual(expect.arrayContaining(["assignee", "priority", "updatedAt"]));
  store.getState().applyView(undefined, { id: "custom", layout: "board", hiddenColumns: [], filters: {}, cardProperties: [] });
  expect(createIssueViewStore(storage, "one", "owner").getState().cardProperties).toEqual([]);
  store.getState().applyView(undefined, { id: "default", layout: "board", hiddenColumns: [], filters: {} });
  expect(store.getState().cardProperties).toContain("updatedAt");
});

test("issue section choices persist separately by member, workspace and section", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one", "owner");
  store.getState().setIssueSectionOpen("summon", true);
  store.getState().setIssueSectionOpen("deliverables", true);
  store.getState().setIssueSectionOpen("summon", false);
  expect(createIssueViewStore(storage, "one", "owner").getState().expandedIssueSections).toEqual(["deliverables"]);
  expect(createIssueViewStore(storage, "one", "other").getState().expandedIssueSections).toEqual([]);
  expect(createIssueViewStore(storage, "two", "owner").getState().expandedIssueSections).toEqual([]);
});

test("table property columns toggle in order, persist per member and ignore malformed storage", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one", "owner");
  expect(store.getState().propertyColumns).toEqual([]);
  store.getState().togglePropertyColumn("severity");
  store.getState().togglePropertyColumn("estimate");
  store.getState().togglePropertyColumn("severity");
  store.getState().togglePropertyColumn("team");
  expect(createIssueViewStore(storage, "one", "owner").getState().propertyColumns).toEqual(["estimate", "team"]);
  expect(createIssueViewStore(storage, "one", "other").getState().propertyColumns).toEqual([]);
  storage.setItem("baton.issue-view.two.owner", JSON.stringify({ state: { propertyColumns: [1, "x"] }, version: 1 }));
  expect(createIssueViewStore(storage, "two", "owner").getState().propertyColumns).toEqual([]);
});

test("restores board filters only within the same workspace, member and project", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one", "owner");
  expect(store.getState()).toMatchObject({ view: "board", hiddenColumns: ["cancelled"], filters: { workspace: {}, projects: {} } });
  store.getState().setView("list");
  store.getState().toggleColumn("cancelled");
  store.getState().toggleColumn("done");
  store.getState().setFilters(undefined, { q: "draft", statusKey: ["done"], typeKey: "bug" });
  store.getState().setFilters("atlas", { assignee: "none", priority: "high" });
  store.getState().setFilters("boreal", { q: "release" });
  store.getState().setFilters("atlas", {});
  expect(store.getState().filters).toEqual({
    workspace: { q: "draft", statusKey: ["done"], typeKey: "bug" },
    projects: { atlas: {}, boreal: { q: "release" } },
  });
  expect(createIssueViewStore(storage, "one", "owner").getState()).toMatchObject({
    view: "list", hiddenColumns: ["done"], filters: store.getState().filters,
  });
  expect(createIssueViewStore(storage, "one", "other").getState().filters).toEqual({ workspace: {}, projects: {} });
  expect(createIssueViewStore(storage, "two", "owner").getState()).toMatchObject({
    view: "board", hiddenColumns: ["cancelled"], filters: { workspace: {}, projects: {} },
  });
});

test("applying a saved view replaces only that page and remembers which view is open", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one", "owner");
  const other = createIssueViewStore(storage, "one", "other");
  store.getState().setFilters(undefined, { q: "mine" });
  store.getState().setFilters("atlas", { priority: "low" });
  store.getState().setFilters("boreal", { q: "release" });
  other.getState().setFilters("atlas", { q: "theirs" });

  store.getState().applyView("atlas", {
    id: "view-1", layout: "list", hiddenColumns: ["done", "done"], filters: { assignee: "none", statusKey: ["todo"] },
  });
  expect(store.getState()).toMatchObject({
    view: "list", hiddenColumns: ["done"],
    filters: { workspace: { q: "mine" }, projects: { atlas: { assignee: "none", statusKey: ["todo"] }, boreal: { q: "release" } } },
    activeViews: { projects: { atlas: "view-1" } },
  });
  expect(store.getState().activeViews.workspace).toBeUndefined();
  expect(other.getState().filters.projects).toEqual({ atlas: { q: "theirs" } });
  expect(other.getState().activeViews).toEqual({ projects: {} });

  store.getState().applyView(undefined, { id: "view-2", layout: "board", hiddenColumns: [], filters: {} });
  // Editing the filters keeps the view selected, so the page can offer to update it.
  store.getState().setFilters(undefined, { q: "changed" });
  expect(store.getState().activeViews).toEqual({ workspace: "view-2", projects: { atlas: "view-1" } });
  expect(store.getState().filters.projects["atlas"]).toEqual({ assignee: "none", statusKey: ["todo"] });

  const restored = createIssueViewStore(storage, "one", "owner").getState();
  expect(restored.activeViews).toEqual({ workspace: "view-2", projects: { atlas: "view-1" } });
  expect(restored.filters.workspace).toEqual({ q: "changed" });
  expect(createIssueViewStore(storage, "one", "other").getState().activeViews).toEqual({ projects: {} });

  store.getState().setActiveView("atlas", undefined);
  store.getState().setActiveView(undefined, "view-3");
  expect(store.getState().activeViews).toEqual({ workspace: "view-3", projects: {} });
  expect(store.getState().filters.projects["atlas"]).toEqual({ assignee: "none", statusKey: ["todo"] });
});

test("stored preferences without a selected view, or with a malformed one, start with none", () => {
  const storage = createMemoryStorage();
  const key = "baton.issue-view.one.owner";
  storage.setItem(key, JSON.stringify({ state: { view: "list", hiddenColumns: [], filters: { workspace: { q: "kept" }, projects: {} } }, version: 0 }));
  expect(createIssueViewStore(storage, "one", "owner").getState()).toMatchObject({
    view: "list", filters: { workspace: { q: "kept" } }, activeViews: { projects: {} },
  });
  storage.setItem(key, JSON.stringify({ state: { view: "list", hiddenColumns: [], filters: { workspace: {}, projects: {} }, activeViews: { workspace: 7 } }, version: 0 }));
  expect(createIssueViewStore(storage, "one", "owner").getState().activeViews).toEqual({ projects: {} });
});

test("persists and restores rolling createdWindow and updatedWindow filters across workspace and project views", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one", "owner");
  store.getState().setFilters(undefined, { createdWindow: "7d", updatedWindow: "24h" });
  store.getState().applyView("atlas", {
    id: "view-recent",
    layout: "board",
    hiddenColumns: [],
    filters: { createdWindow: "30d", updatedWindow: "90d" },
  });

  const restored = createIssueViewStore(storage, "one", "owner").getState();
  expect(restored.filters.workspace).toEqual({ createdWindow: "7d", updatedWindow: "24h" });
  expect(restored.filters.projects["atlas"]).toEqual({ createdWindow: "30d", updatedWindow: "90d" });
});

test("issueDetailSidebarOpen defaults to true, persists per workspace/member, and ignores malformed storage", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one", "owner");
  expect(store.getState().issueDetailSidebarOpen).toBe(true);

  store.getState().toggleIssueDetailSidebar();
  expect(store.getState().issueDetailSidebarOpen).toBe(false);
  expect(createIssueViewStore(storage, "one", "owner").getState().issueDetailSidebarOpen).toBe(false);
  expect(createIssueViewStore(storage, "one", "other").getState().issueDetailSidebarOpen).toBe(true);

  store.getState().setIssueDetailSidebarOpen(true);
  expect(createIssueViewStore(storage, "one", "owner").getState().issueDetailSidebarOpen).toBe(true);

  storage.setItem("baton.issue-view.one.owner", JSON.stringify({
    state: { issueDetailSidebarOpen: "invalid" }, version: 1,
  }));
  expect(createIssueViewStore(storage, "one", "owner").getState().issueDetailSidebarOpen).toBe(true);
});

test("project list display choices persist per member and workspace and ignore malformed values", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one", "owner");
  expect(store.getState().projectList).toEqual(DEFAULT_PROJECT_LIST_DISPLAY);
  store.getState().setProjectListDisplay({ layout: "board", groupBy: "folder", sortField: "name", sortDir: "desc", columns: ["lead"] });

  expect(createIssueViewStore(storage, "one", "owner").getState().projectList)
    .toEqual({ layout: "board", groupBy: "folder", sortField: "name", sortDir: "desc", columns: ["lead"] });
  expect(createIssueViewStore(storage, "one", "other").getState().projectList).toEqual(DEFAULT_PROJECT_LIST_DISPLAY);

  storage.setItem("baton.issue-view.two.owner", JSON.stringify({
    state: { projectList: { layout: "grid", groupBy: "folder", sortField: 3, columns: ["lead", "bogus"] } }, version: 1,
  }));
  expect(createIssueViewStore(storage, "two", "owner").getState().projectList)
    .toEqual({ ...DEFAULT_PROJECT_LIST_DISPLAY, groupBy: "folder" });
});
