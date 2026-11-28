import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { createIssueViewStore } from "./view-store";

test("restores board filters only within the same workspace, member and project", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one", "owner");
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
  expect(createIssueViewStore(storage, "one", "owner").getState()).toMatchObject({
    view: "list", hiddenColumns: ["done"], filters: store.getState().filters,
  });
  expect(createIssueViewStore(storage, "one", "other").getState().filters).toEqual({ workspace: {}, projects: {} });
  expect(createIssueViewStore(storage, "two", "owner").getState()).toMatchObject({
    view: "board", hiddenColumns: ["cancelled"], filters: { workspace: {}, projects: {} },
  });
});
