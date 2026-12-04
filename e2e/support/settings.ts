import { expect, type Page } from "@playwright/test";
import { t, type MessageKey } from "../../packages/views/i18n";

type Key = MessageKey;

export const settingsDialog = (page: Page) => page.getByRole("dialog", { name: t("settings"), exact: true });

/** The scrolling pane that holds a section's page, without the dialog's own navigation and close button. */
export const settingsContent = (page: Page, section: Key) =>
  settingsDialog(page).getByRole("region", { name: t(section), exact: true });

/** Opens settings from the sidebar and, when given, switches to a section. */
export async function openSettings(page: Page, section?: Key) {
  await page.getByRole("navigation", { name: t("workspaceNav"), exact: true })
    .getByRole("link", { name: t("settings"), exact: true }).click();
  const dialog = settingsDialog(page);
  await expect(dialog).toBeVisible();
  if (section) {
    const nav = dialog.getByRole("navigation", { name: t("settingsNav"), exact: true });
    const target = nav.getByRole("link", { name: t(section), exact: true });
    if (!(await target.isVisible())) {
      const advanced = nav.getByRole("button", { name: t("settingsGroupAdvanced"), exact: true });
      if (await advanced.isVisible()) await advanced.click();
    }
    await target.click();
    await expect(settingsContent(page, section)).toBeVisible();
  }
  return dialog;
}

/** Settings are modal: close them before using the page underneath. */
export async function closeSettings(page: Page) {
  const dialog = settingsDialog(page);
  await dialog.getByRole("button", { name: t("settingsClose"), exact: true }).click();
  await expect(dialog).toBeHidden();
}
