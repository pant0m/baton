import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace } from "./support/work";

test("knowledge base folders, sidebar row menus, full-text search, and toggleable outline work end-to-end", async ({
  page,
}) => {
  const ws = await workspace(page);
  await page.goto(`/${ws.slug}/docs`);

  const sidebar = page.getByRole("complementary", { name: t("docsSidebarLabel") });

  // 1. Create a root folder via top + menu.
  await sidebar.getByRole("button", { name: t("docsCreateMenu"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("docsNewFolder"), exact: true }).click();
  const folderDialog = page.getByRole("dialog", { name: t("docsFolderCreateDialogTitle") });
  await folderDialog.getByLabel(t("docsFolderNameLabel")).fill("Engineering");
  await folderDialog.getByRole("button", { name: t("docsFolderCreateSubmit"), exact: true }).click();
  await expect(folderDialog).toBeHidden();
  await expect(sidebar.getByText("Engineering", { exact: true })).toBeVisible();

  // 2. Create a nested subfolder via folder row "..." menu.
  await sidebar.getByRole("button", { name: t("docsFolderActions", { name: "Engineering" }) }).click();
  await page.getByRole("menuitem", { name: t("docsNewFolder"), exact: true }).click();
  const subFolderDialog = page.getByRole("dialog", { name: t("docsFolderCreateDialogTitle") });
  await subFolderDialog.getByLabel(t("docsFolderNameLabel")).fill("Storage");
  await subFolderDialog.getByRole("button", { name: t("docsFolderCreateSubmit"), exact: true }).click();
  await expect(subFolderDialog).toBeHidden();
  await expect(sidebar.getByText("Storage", { exact: true })).toBeVisible();

  // 3. Create a document inside Storage via folder row "..." menu (instant create, no dialog).
  await sidebar.getByRole("button", { name: t("docsFolderActions", { name: "Storage" }) }).click();
  await page.getByRole("menuitem", { name: t("docsNewDoc"), exact: true }).click();
  await expect(page.getByRole("dialog", { name: t("docCreateDialogTitle") })).toHaveCount(0);
  const titleInput = page.getByLabel(t("docTitleLabel"), { exact: true });
  await expect(titleInput).toHaveValue(t("docUntitled"));
  await titleInput.fill("WAL Replication Guide");
  const editor = page.getByLabel(t("docContentLabel"), { exact: true });
  await editor.click();
  await page.keyboard.type("# Architecture");
  await page.keyboard.press("Enter");
  await page.keyboard.type("Uses unique-wal-checksum-token for durability.");
  await page.keyboard.press("Enter");
  await page.keyboard.type("## Failover");
  await page.keyboard.press("Enter");
  await page.keyboard.type("Automatic standby promotion.");
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();
  await expect(sidebar.getByRole("link", { name: "WAL Replication Guide" })).toBeVisible();

  // 4. Toggleable Outline works even with 2 headings AND on < xl viewport!
  await page.setViewportSize({ width: 1024, height: 820 });
  const outlineBtn = page.getByRole("button", { name: t("docsOutlineToggle") });
  await expect(outlineBtn).toBeVisible();
  await outlineBtn.click();
  const outlineNav = page.getByRole("navigation", { name: t("docsOutlineTitle") });
  await expect(outlineNav.getByRole("button", { name: /Architecture/ })).toBeVisible();
  await expect(outlineNav.getByRole("button", { name: /Failover/ })).toBeVisible();
  await outlineNav.getByRole("button", { name: /Failover/ }).click();
  await expect(outlineNav).toBeHidden();
  await page.setViewportSize({ width: 1440, height: 900 });

  // 5. Full-text sidebar search finds body-only keyword and restores tree on clear.
  const searchBox = sidebar.getByRole("searchbox", { name: t("docsSearchPlaceholder") });
  await searchBox.fill("unique-wal-checksum-token");
  await expect(sidebar.getByText(/unique-wal-checksum-token/)).toBeVisible();
  await expect(sidebar.getByText("Engineering", { exact: true })).toBeHidden();
  await searchBox.fill("");
  await expect(sidebar.getByText("Engineering", { exact: true })).toBeVisible();

  // 6. Rename folder via folder row "..." menu.
  await sidebar.getByRole("button", { name: t("docsFolderActions", { name: "Storage" }) }).click();
  await page.getByRole("menuitem", { name: t("docsRenameAction"), exact: true }).click();
  const renameDialog = page.getByRole("dialog", { name: t("docsFolderRenameDialogTitle") });
  await renameDialog.getByLabel(t("docsFolderNameLabel")).fill("Database");
  await renameDialog.getByRole("button", { name: t("docsFolderRenameSubmit"), exact: true }).click();
  await expect(renameDialog).toBeHidden();
  await expect(sidebar.getByText("Database", { exact: true })).toBeVisible();

  // 7. Delete folder -> doc inside is promoted up safely, not deleted!
  await sidebar.getByRole("button", { name: t("docsFolderActions", { name: "Database" }) }).click();
  await page.getByRole("menuitem", { name: t("docDeleteAction"), exact: true }).click();
  const confirmDialog = page.getByRole("dialog", { name: t("docsFolderDeleteConfirmTitle") });
  await confirmDialog.getByRole("button", { name: t("docsFolderDeleteConfirmTitle"), exact: true }).click();
  await expect(confirmDialog).toBeHidden();
  await expect(sidebar.getByText("Database", { exact: true })).toBeHidden();
  await expect(sidebar.getByRole("link", { name: "WAL Replication Guide" })).toBeVisible();
});
