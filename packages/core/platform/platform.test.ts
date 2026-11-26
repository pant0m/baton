// @vitest-environment node
import { expect, test } from "vitest";
import { createLastWorkspaceStore } from "./last-workspace-store";
import { createMemoryStorage } from "./storage";
import { getCurrentWorkspaceId, getCurrentWorkspaceSlug, setCurrentWorkspace } from "./workspace";

test("current workspace mirror round-trips and clears", () => {
  setCurrentWorkspace("acme", "workspace-1");
  expect(getCurrentWorkspaceSlug()).toBe("acme");
  expect(getCurrentWorkspaceId()).toBe("workspace-1");

  setCurrentWorkspace(null, null);
  expect(getCurrentWorkspaceSlug()).toBeNull();
  expect(getCurrentWorkspaceId()).toBeNull();
});

test("last workspace slug persists through the storage adapter", () => {
  const storage = createMemoryStorage();
  const firstStore = createLastWorkspaceStore(storage);
  expect(firstStore.getState().slug).toBeNull();

  firstStore.getState().setSlug("acme");
  expect(storage.getItem("baton.last-workspace")).not.toBeNull();

  const restoredStore = createLastWorkspaceStore(storage);
  expect(restoredStore.getState().slug).toBe("acme");
  restoredStore.getState().setSlug(null);
  expect(createLastWorkspaceStore(storage).getState().slug).toBeNull();
});

test.each(['{"state":{"slug":42}}', '{"state":{"slug":"/evil.example"}}', '{"state":null}'])(
  "invalid persisted slug resets to null for %s",
  (stored) => {
    const storage = createMemoryStorage();
    storage.setItem("baton.last-workspace", stored);
    expect(createLastWorkspaceStore(storage).getState().slug).toBeNull();
  },
);

test("a persisted action cannot replace setSlug and only slug is persisted", () => {
  const storage = createMemoryStorage();
  storage.setItem("baton.last-workspace", '{"state":{"slug":"acme","setSlug":"injected"}}');

  const store = createLastWorkspaceStore(storage);
  expect(store.getState().slug).toBe("acme");
  store.getState().setSlug("new-team");

  expect(JSON.parse(storage.getItem("baton.last-workspace") ?? "")).toEqual({
    state: { slug: "new-team" },
    version: 0,
  });
});
