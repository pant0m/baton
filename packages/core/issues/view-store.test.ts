import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { createIssueViewStore } from "./view-store";

test("persists view and hidden columns by workspace, with session-only filters", () => {
  const storage = createMemoryStorage();
  const store = createIssueViewStore(storage, "one");
  expect(store.getState()).toMatchObject({ view: "board", hiddenColumns: ["cancelled"], filters: {} });
  store.getState().setView("list");
  store.getState().toggleColumn("cancelled");
  store.getState().toggleColumn("done");
  store.getState().setFilters({ q: "draft" });
  expect(store.getState().filters).toEqual({ q: "draft" });
  expect(createIssueViewStore(storage, "one").getState()).toMatchObject({
    view: "list", hiddenColumns: ["done"], filters: {},
  });
  expect(createIssueViewStore(storage, "two").getState()).toMatchObject({
    view: "board", hiddenColumns: ["cancelled"], filters: {},
  });
});
