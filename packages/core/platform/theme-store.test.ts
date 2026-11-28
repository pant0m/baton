import { expect, test } from "vitest";
import { createMemoryStorage } from "./storage";
import { createThemeStore, THEME_STORAGE_KEY } from "./theme-store";

test("theme defaults to following the system", () => {
  const store = createThemeStore(createMemoryStorage());
  expect(store.getState().theme).toBe("system");
});

test("theme preference persists only the chosen theme and restores it", () => {
  const storage = createMemoryStorage();
  const store = createThemeStore(storage);
  store.getState().setTheme("dark");
  expect(THEME_STORAGE_KEY).toBe("baton.theme");
  expect(JSON.parse(storage.getItem(THEME_STORAGE_KEY) ?? "")).toEqual({ state: { theme: "dark" }, version: 0 });
  expect(createThemeStore(storage).getState().theme).toBe("dark");
  createThemeStore(storage).getState().setTheme("light");
  expect(createThemeStore(storage).getState().theme).toBe("light");
  createThemeStore(storage).getState().setTheme("system");
  expect(createThemeStore(storage).getState().theme).toBe("system");
});

test.each([null, {}, { theme: "sepia" }, { theme: 1 }, { theme: null }, "dark"])(
  "falls back to system for invalid theme data %j",
  state => {
    const storage = createMemoryStorage();
    storage.setItem(THEME_STORAGE_KEY, JSON.stringify({ state, version: 0 }));
    const store = createThemeStore(storage);
    expect(store.getState().theme).toBe("system");
    store.getState().setTheme("light");
    expect(store.getState().theme).toBe("light");
  },
);

test("ignores unparsable persisted theme data", () => {
  const storage = createMemoryStorage();
  storage.setItem(THEME_STORAGE_KEY, "{not json");
  expect(createThemeStore(storage).getState().theme).toBe("system");
});
