import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { createIssueViewStore } from "./view-store";

test("persists view and hidden columns by workspace, with session-only filters", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one");
  expect(store.getState()).toMatchObject({ view: "board", hiddenColumns: ["cancelled"], filters: { workspace: {}, projects: {} } });
  store.getState().setView("list");
  store.getState().toggleColumn("cancelled");
  store.getState().toggleColumn("done");
  store.getState().setFilters(undefined, { q: "draft", statusKey: ["done"] });
  store.getState().setFilters("atlas", { assignee: "none", priority: "high" });
  store.getState().setFilters("boreal", { q: "release" });
  store.getState().setFilters("atlas", {});
  expect(store.getState().filters).toEqual({
    workspace: { q: "draft", statusKey: ["done"] },
    projects: { atlas: {}, boreal: { q: "release" } },
  });
  expect(JSON.parse(storage.getItem("baton.issue-view.one")!)).toEqual({
    state: { view: "list", hiddenColumns: ["done"] }, version: 0,
  });
  expect(createIssueViewStore(storage, "one").getState()).toMatchObject({
    view: "list", hiddenColumns: ["done"], filters: { workspace: {}, projects: {} },
  });
  expect(createIssueViewStore(storage, "two").getState()).toMatchObject({
    view: "board", hiddenColumns: ["cancelled"], filters: { workspace: {}, projects: {} },
  });
});
