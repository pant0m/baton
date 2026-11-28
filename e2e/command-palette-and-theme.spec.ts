import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { webUrl } from "./support/ports";
import { workspace } from "./support/work";

const html = (page: Page) => page.locator("html");
const palette = (page: Page) => page.getByRole("dialog", { name: t("commandPaletteLabel"), exact: true });
const themeRadio = (page: Page, label: string) => page.getByRole("radio", { name: new RegExp(`^${label}`, "u") });

test("the appearance setting applies, survives a reload without a flash, and can follow the system", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  await page.goto(`/${owner.slug}/settings/appearance`);
  await expect(page.getByRole("heading", { name: t("appearance"), level: 1 })).toBeVisible();
  await expect(themeRadio(page, t("themeSystem"))).toHaveAttribute("aria-checked", "true");
  await expect(html(page)).not.toHaveAttribute("data-theme");

  await themeRadio(page, t("themeDark")).click();
  await expect(themeRadio(page, t("themeDark"))).toHaveAttribute("aria-checked", "true");
  await expect(html(page)).toHaveAttribute("data-theme", "dark");

  // Record the theme the moment <body> is parsed, before any app script can hydrate.
  await page.addInitScript(() => {
    const observer = new MutationObserver(() => {
      if (!document.body) return;
      (window as unknown as { themeAtFirstBody?: string }).themeAtFirstBody = document.documentElement.dataset.theme ?? "none";
      observer.disconnect();
    });
    observer.observe(document, { childList: true, subtree: true });
  });
  await page.reload();
  expect(await page.evaluate(() => (window as unknown as { themeAtFirstBody?: string }).themeAtFirstBody)).toBe("dark");
  await expect(html(page)).toHaveAttribute("data-theme", "dark");
  await expect(themeRadio(page, t("themeDark"))).toHaveAttribute("aria-checked", "true");

  await themeRadio(page, t("themeLight")).click();
  await expect(html(page)).toHaveAttribute("data-theme", "light");
  await themeRadio(page, t("themeSystem")).click();
  await expect(html(page)).not.toHaveAttribute("data-theme");
  await page.reload();
  await expect(themeRadio(page, t("themeSystem"))).toHaveAttribute("aria-checked", "true");
  await expect(html(page)).not.toHaveAttribute("data-theme");
});

test("quick-create files an issue, the ⌘K palette finds it by keyboard, and switches the theme", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const title = "CMDK-TEST palette search";
  await page.goto(`/${owner.slug}/projects`);
  await expect(page.getByRole("heading", { name: t("projects"), level: 1 })).toBeVisible();

  await page.getByRole("button", { name: t("quickNewIssue"), exact: true }).click();
  const dialog = page.getByRole("dialog", { name: t("issueNew"), exact: true });
  await dialog.getByLabel(t("issueTitle"), { exact: true }).fill(title);
  const created = page.waitForResponse(response => new URL(response.url()).pathname === "/api/issues" &&
    response.request().method() === "POST");
  await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
  const response = await created;
  expect(response.status()).toBe(201);
  const { identifier } = await response.json() as { identifier: string };
  await expect(dialog).toBeHidden();
  await expect(page).toHaveURL(`/${owner.slug}/projects`);

  await page.keyboard.press("Control+k");
  await expect(palette(page)).toBeVisible();
  const input = palette(page).getByRole("combobox", { name: t("quickSearch"), exact: true });
  await expect(input).toBeFocused();
  const searched = page.waitForResponse(response => {
    const url = new URL(response.url());
    return url.pathname === "/api/issues" && url.searchParams.get("q") === title && url.searchParams.get("limit") === "8";
  });
  await input.fill(title);
  expect((await searched).status()).toBe(200);
  const issues = palette(page).getByRole("group", { name: t("commandGroupIssues"), exact: true });
  const result = issues.getByRole("option", { name: new RegExp(identifier, "u") });
  await expect(result).toContainText(title);
  await input.press("ArrowDown");
  await expect(result).toHaveAttribute("aria-selected", "true");
  await input.press("Enter");
  await expect(palette(page)).toBeHidden();
  await expect(page).toHaveURL(`/${owner.slug}/issues/${identifier}`);
  await expect(page.getByRole("heading", { name: title, exact: true })).toBeVisible();

  await page.keyboard.press("Control+k");
  await palette(page).getByRole("combobox", { name: t("quickSearch"), exact: true }).fill("深色");
  const dark = palette(page).getByRole("option", { name: t("commandSwitchDark"), exact: true });
  await expect(dark).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Enter");
  await expect(palette(page)).toBeHidden();
  await expect(html(page)).toHaveAttribute("data-theme", "dark");

  await page.keyboard.press("Control+k");
  await expect(palette(page)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(palette(page)).toBeHidden();
});
