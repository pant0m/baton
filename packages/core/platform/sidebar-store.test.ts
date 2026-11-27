import { expect, test } from "vitest";
import { createSidebarStore } from "./sidebar-store";
import { createMemoryStorage } from "./storage";

test("sidebar starts expanded and persists only the collapse preference", () => {
  const storage = createMemoryStorage();
  const store = createSidebarStore(storage);
  expect(store.getState().collapsed).toBe(false);
  store.getState().toggle();
  expect(JSON.parse(storage.getItem("baton.sidebar") ?? "")).toEqual({ state: { collapsed: true }, version: 0 });
  const restored = createSidebarStore(storage);
  expect(restored.getState().collapsed).toBe(true);
  restored.getState().setCollapsed(false);
  expect(createSidebarStore(storage).getState().collapsed).toBe(false);
});

test.each([null, {}, { collapsed: "true" }, { collapsed: 1 }])("ignores invalid sidebar data %j", state => {
  const storage = createMemoryStorage();
  storage.setItem("baton.sidebar", JSON.stringify({ state, version: 0 }));
  const store = createSidebarStore(storage);
  expect(store.getState().collapsed).toBe(false);
  store.getState().toggle();
  expect(store.getState().collapsed).toBe(true);
});
