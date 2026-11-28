import { createMemoryStorage, THEME_STORAGE_KEY } from "@baton/core";
import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { t } from "../i18n";
import { useTheme } from "../platform/theme-provider";
import { setup } from "../test-support";
import { AppearancePage } from "./appearance-page";

afterEach(() => { delete document.documentElement.dataset.theme; });

const persistedTheme = (storage: ReturnType<typeof createMemoryStorage>) =>
  (JSON.parse(storage.getItem(THEME_STORAGE_KEY) ?? "null") as { state: { theme: string } } | null)?.state.theme;

test("AppearancePage offers three themes and follows the system by default", () => {
  setup(<AppearancePage />);

  expect(screen.getByRole("heading", { level: 1, name: t("appearance") })).toBeTruthy();
  const group = screen.getByRole("radiogroup", { name: t("appearanceTheme") });
  expect(group).toBeTruthy();
  const radios = screen.getAllByRole("radio");
  expect(radios.map(radio => radio.textContent)).toEqual([
    expect.stringContaining(t("themeLight")),
    expect.stringContaining(t("themeDark")),
    expect.stringContaining(t("themeSystem")),
  ]);
  expect(screen.getByRole("radio", { name: new RegExp(t("themeSystem")) }).getAttribute("aria-checked")).toBe("true");
  expect(document.documentElement.dataset.theme).toBeUndefined();
});

test("choosing a theme updates the document and persists the preference", () => {
  const themeStorage = createMemoryStorage();
  setup(<AppearancePage />, { themeStorage });
  const radio = (label: string) => screen.getByRole("radio", { name: new RegExp(label) });

  fireEvent.click(radio(t("themeDark")));
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(radio(t("themeDark")).getAttribute("aria-checked")).toBe("true");
  expect(persistedTheme(themeStorage)).toBe("dark");

  fireEvent.click(radio(t("themeLight")));
  expect(document.documentElement.dataset.theme).toBe("light");
  expect(persistedTheme(themeStorage)).toBe("light");

  fireEvent.click(radio(t("themeSystem")));
  expect(document.documentElement.dataset.theme).toBeUndefined();
  expect(persistedTheme(themeStorage)).toBe("system");
});

test("arrow keys move the selection between theme options", () => {
  setup(<AppearancePage />);
  const group = screen.getByRole("radiogroup", { name: t("appearanceTheme") });

  fireEvent.keyDown(group, { key: "ArrowRight" });
  expect(document.documentElement.dataset.theme).toBe("light");
  expect(document.activeElement).toBe(screen.getByRole("radio", { name: new RegExp(t("themeLight")) }));
  fireEvent.keyDown(group, { key: "ArrowLeft" });
  expect(document.documentElement.dataset.theme).toBeUndefined();
});

test("a saved preference is applied on mount", () => {
  const themeStorage = createMemoryStorage();
  themeStorage.setItem(THEME_STORAGE_KEY, JSON.stringify({ state: { theme: "dark" }, version: 0 }));
  setup(<AppearancePage />, { themeStorage });
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(screen.getByRole("radio", { name: new RegExp(t("themeDark")) }).getAttribute("aria-checked")).toBe("true");
});

test("useTheme requires a ThemeProvider", () => {
  function Probe() {
    useTheme();
    return null;
  }
  expect(() => render(<Probe />)).toThrow("ThemeProvider is required");
});
