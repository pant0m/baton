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
