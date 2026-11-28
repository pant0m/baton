import { expect, test } from "vitest";
import { createMemoryStorage as memoryStorage, type StorageAdapter } from "./storage";
import { buildThemeInitScript, createThemeStore, THEME_STORAGE_KEY, type ThemePreference } from "./theme-store";

test("theme defaults to following the system", () => {
  const store = createThemeStore(memoryStorage());
  expect(store.getState().theme).toBe("system");
});

test("theme preference persists only the chosen theme and restores it", () => {
  const storage = memoryStorage();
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
    const storage = memoryStorage();
    storage.setItem(THEME_STORAGE_KEY, JSON.stringify({ state, version: 0 }));
    const store = createThemeStore(storage);
    expect(store.getState().theme).toBe("system");
    store.getState().setTheme("light");
    expect(store.getState().theme).toBe("light");
  },
);

test("ignores unparsable persisted theme data", () => {
  const storage = memoryStorage();
  storage.setItem(THEME_STORAGE_KEY, "{not json");
  expect(createThemeStore(storage).getState().theme).toBe("system");
});

/** Runs the boot script against `storage` the way the browser would, returning the theme it applied. */
function runThemeInitScript(storage: StorageAdapter): string | undefined {
  const dataset: Record<string, string> = {};
  const localStorage = { getItem: (key: string) => storage.getItem(key) };
  new Function("localStorage", "document", buildThemeInitScript())(localStorage, { documentElement: { dataset } });
  return dataset.theme;
}

const explicitTheme = (theme: ThemePreference) => (theme === "system" ? undefined : theme);

test.each(["light", "dark", "system"] as const)("boot script applies the same %s theme the store restores", theme => {
  const storage = memoryStorage();
  createThemeStore(storage).getState().setTheme(theme);
  const restored = createThemeStore(storage).getState().theme;
  expect(restored).toBe(theme);
  expect(runThemeInitScript(storage)).toBe(explicitTheme(restored));
});

test.each([
  ["nothing stored", undefined],
  ["corrupted JSON", "{not json"],
  ["a non-object", JSON.stringify("dark")],
  ["an unknown theme", JSON.stringify({ state: { theme: "sepia" }, version: 0 })],
  ["a missing state", JSON.stringify({ version: 0 })],
])("boot script and store both fall back to the system theme for %s", (_case, raw) => {
  const storage = memoryStorage();
  if (raw !== undefined) storage.setItem(THEME_STORAGE_KEY, raw);
  const restored = createThemeStore(storage).getState().theme;
  expect(restored).toBe("system");
  expect(runThemeInitScript(storage)).toBe(explicitTheme(restored));
});
