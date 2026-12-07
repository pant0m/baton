import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { errorMessage } from "../shared/error-message";
import { AuthGuard } from "../shared/auth-guard";
import { click, me, setup, workspace } from "../test-support";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AppShell } from "./app-shell";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

const trigger = () => screen.getByRole("button", { name: t("accountMenu", { name: me.user.name }) });

async function mountShell(options: Parameters<typeof setup>[1] = {}) {
  const view = setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}><AppShell>content</AppShell></WorkspaceGuard></AuthGuard>, {
    cachedMe: me,
    ...options,
    api: { listPins: vi.fn().mockResolvedValue({ pins: [] }), ...options.api },
  });
  await screen.findByText("content");
  return view;
}

async function openMenu() {
  fireEvent.click(trigger());
  return screen.findByRole("menu", { name: t("accountMenu", { name: me.user.name }) });
}

test("the account row opens a menu with the member's identity and the account actions", async () => {
  await mountShell();
  expect(trigger().getAttribute("aria-haspopup")).toBe("menu");
  const menu = await openMenu();
  expect(trigger().getAttribute("aria-expanded")).toBe("true");
  expect(within(menu).getByText(me.user.email)).toBeTruthy();
  expect(within(menu).getAllByText(me.user.name).length).toBeGreaterThan(0);
  expect(within(menu).getAllByRole("menuitem").map(item => item.getAttribute("aria-label") ?? item.textContent)).toEqual([
    t("settingsProfile"), t("appearanceTheme"), t("profileLanguage"), t("shortcutsDialogTitle"), t("logout"),
  ]);
  expect(within(menu).getByRole("menuitem", { name: t("profileLanguage") }).getAttribute("aria-description"))
    .toBe(t("languageSimplifiedChinese"));
});

test("Profile opens the profile settings", async () => {
  await mountShell();
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("settingsProfile") }));
  const dialog = await screen.findByRole("dialog", { name: t("settings") });
  expect(within(dialog).getAllByRole("link", { name: t("settingsProfile") }).some(link => link.getAttribute("aria-current") === "page")).toBe(true);
});

test("choosing a theme uses the same state as the appearance settings", async () => {
  const { theme } = await mountShell();
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("appearanceTheme") }));
  const choices = within(await screen.findByRole("menu", { name: t("appearanceTheme") })).getAllByRole("menuitemradio");
  expect(choices.map(choice => choice.textContent?.replace("✓", ""))).toEqual([t("themeLight"), t("themeDark"), t("themeSystem")]);
  fireEvent.click(choices[1]!);
  expect(theme.getState().theme).toBe("dark");
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
});

test("choosing a language saves it on the account like the profile card does", async () => {
  const { api } = await mountShell();
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("profileLanguage") }));
  const choices = within(await screen.findByRole("menu", { name: t("profileLanguage") })).getAllByRole("menuitemradio");
  expect(choices.map(choice => choice.textContent?.replace("✓", ""))).toEqual([t("languageSimplifiedChinese"), t("languageEnglish")]);
  expect(choices[0]!.getAttribute("aria-checked")).toBe("true");
  fireEvent.click(choices[1]!);
  await waitFor(() => expect(api.updateMe).toHaveBeenCalledWith({ interfaceLanguage: "en" }));
});

test("a failed language save shows the error beside the account row", async () => {
  await mountShell({ api: { updateMe: vi.fn().mockRejectedValue(new Error("save failed")) } });
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("profileLanguage") }));
  fireEvent.click((await screen.findAllByRole("menuitemradio"))[1]!);
  expect((await screen.findByRole("alert")).textContent).toContain(errorMessage(new Error("save failed")));
});

test("Keyboard shortcuts opens the shortcuts dialog", async () => {
  await mountShell();
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("shortcutsDialogTitle") }));
  expect(await screen.findByRole("dialog", { name: t("shortcutsDialogTitle") })).toBeTruthy();
});

test("Sign out calls the sign-out mutation", async () => {
  const { api } = await mountShell();
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("logout") }));
  await waitFor(() => expect(api.logout).toHaveBeenCalledTimes(1));
});

test("a failed sign-out keeps its error visible", async () => {
  await mountShell({ api: { logout: vi.fn().mockRejectedValue(new Error("sign out failed")) } });
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("logout") }));
  expect((await screen.findByRole("alert")).textContent).toContain(errorMessage(new Error("sign out failed")));
});

test("Enter opens the menu on the first item and Escape closes it back to the row", async () => {
  await mountShell();
  trigger().focus();
  click(t("accountMenu", { name: me.user.name }));
  const first = await screen.findByRole("menuitem", { name: t("settingsProfile") });
  await waitFor(() => expect(document.activeElement).toBe(first));
  fireEvent.keyDown(first, { key: "ArrowDown" });
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: t("appearanceTheme") }));
  fireEvent.keyDown(document.activeElement!, { key: "ArrowRight" });
  const choice = (await screen.findAllByRole("menuitemradio"))[0]!;
  await waitFor(() => expect(document.activeElement).toBe(choice));
  fireEvent.keyDown(choice, { key: "Escape" });
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: t("appearanceTheme") }));
  fireEvent.keyDown(document.activeElement!, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  expect(document.activeElement).toBe(trigger());
  expect(trigger().getAttribute("aria-expanded")).toBe("false");
});

test("a guest gets the same menu", async () => {
  await mountShell({ cachedMe: { ...me, workspaces: [{ ...workspace, role: "guest" }] } });
  const menu = await openMenu();
  expect(within(menu).getAllByRole("menuitem")).toHaveLength(5);
});

test("the collapsed sidebar keeps the avatar as the only visible part of the row", async () => {
  await mountShell();
  click(t("collapseSidebar"));
  expect(trigger().textContent).not.toContain(me.user.name);
  expect(trigger().getAttribute("title")).toBe(me.user.name);
  await openMenu();
  expect(screen.getByRole("menuitem", { name: t("logout") })).toBeTruthy();
});

test("signing out of a session the identity provider can end continues to the provider's sign-out", async () => {
  const endSessionUrl = "https://sso.example.com/realms/corp/logout?id_token_hint=x";
  const { navigation } = await mountShell({ api: { logout: vi.fn().mockResolvedValue({ endSessionUrl }) } });
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("logout") }));
  await waitFor(() => expect(navigation.redirectExternal).toHaveBeenCalledWith(endSessionUrl));
  expect(navigation.replace).not.toHaveBeenCalledWith("/login");
});

test("signing out of any other session goes to the sign-in page", async () => {
  const { navigation } = await mountShell();
  await openMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: t("logout") }));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/login"));
  expect(navigation.redirectExternal).not.toHaveBeenCalled();
});
