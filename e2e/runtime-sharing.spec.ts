import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { joinAsMember } from "./support/member";
import { webUrl } from "./support/ports";
import { workspace, write } from "./support/work";

test.describe.configure({ timeout: 120_000 });

function machineRow(page: Page, name: string) {
  return page.getByRole("row", { name: new RegExp(name, "u") });
}

async function openMachineAction(page: Page, row: Locator, machine: string, item: "runtimeRenameMachine" | "runtimeSharingSettings") {
  await row.getByRole("button", { name: t("runtimeMachineActionsNamed", { name: machine }), exact: true }).click();
  await page.getByRole("menuitem", { name: t(item), exact: true }).click();
}

async function browseStatus(page: Page, workspaceId: string, runtimeId: string) {
  const response = await write(page, "POST", `/api/runtimes/${runtimeId}/browse-dirs`, workspaceId, { path: "" });
  const body = await response.json() as { error?: { code: string } };
  return { status: response.status(), code: body.error?.code };
}

test("a member renames and shares their own machine, and teammates only see and browse it once it is shared with them", async ({ page, browser, baseURL, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const machineOwnerContext = await browser.newContext({ baseURL });
  const teammateContext = await browser.newContext({ baseURL });
  try {
    const machineOwnerPage = await machineOwnerContext.newPage();
    const teammatePage = await teammateContext.newPage();
    await joinAsMember(machineOwnerPage, owner);
    const teammate = await joinAsMember(teammatePage, owner);

    await withDaemon(machineOwnerPage, owner.id, async daemon => {
      await test.step("The owner renames the machine for everyone", async () => {
        await machineOwnerPage.goto(`/${owner.slug}/runtimes`);
        const row = machineRow(machineOwnerPage, daemon.machineName);
        await expect(row.getByText(t("runtimeSharingWorkspace"), { exact: true })).toBeVisible();
        await openMachineAction(machineOwnerPage, row, daemon.machineName, "runtimeRenameMachine");
        const dialog = machineOwnerPage.getByRole("dialog", { name: t("runtimeRenameMachine"), exact: true });
        const name = dialog.getByLabel(t("runtimeMachineNameLabel"), { exact: true });
        await expect(name).toHaveValue(daemon.machineName);
        await name.fill("  Shared build box ");
        await dialog.getByRole("button", { name: t("save"), exact: true }).click();
        await expect(dialog).toBeHidden();
        await expect(machineRow(machineOwnerPage, "Shared build box")).toBeVisible();
      });

      const ownedRow = machineRow(machineOwnerPage, "Shared build box");
      await test.step("Owner only hides the machine from teammates and refuses their RPCs", async () => {
        await openMachineAction(machineOwnerPage, ownedRow, "Shared build box", "runtimeSharingSettings");
        const dialog = machineOwnerPage.getByRole("dialog", { name: t("runtimeSharingTitle", { name: "Shared build box" }), exact: true });
        await dialog.getByRole("radio", { name: t("runtimeSharingPrivate"), exact: true }).click();
        await dialog.getByRole("button", { name: t("save"), exact: true }).click();
        await expect(dialog).toBeHidden();
        await expect(ownedRow.getByText(t("runtimeSharingPrivate"), { exact: true })).toBeVisible();

        await teammatePage.goto(`/${owner.slug}/runtimes`);
        await expect(teammatePage.getByRole("heading", { name: t("runtimes"), level: 1 })).toBeVisible();
        await expect(machineRow(teammatePage, "Shared build box")).toHaveCount(0);
        expect(await browseStatus(teammatePage, owner.id, daemon.runtimeId)).toEqual({ status: 403, code: "runtime_not_shared" });
      });

      await test.step("Sharing with a teammate shows them the machine without its member list or menu", async () => {
        await openMachineAction(machineOwnerPage, ownedRow, "Shared build box", "runtimeSharingSettings");
        const dialog = machineOwnerPage.getByRole("dialog", { name: t("runtimeSharingTitle", { name: "Shared build box" }), exact: true });
        await dialog.getByRole("radio", { name: t("runtimeSharingMembers"), exact: true }).click();
        await dialog.getByRole("searchbox", { name: t("runtimeSharingSearch"), exact: true }).fill(teammate.email);
        await dialog.getByRole("checkbox", { name: teammate.email }).check();
        await dialog.getByRole("button", { name: t("save"), exact: true }).click();
        await expect(dialog).toBeHidden();
        await expect(ownedRow.getByText(t("runtimeSharingMembersCount", { count: 1 }), { exact: true })).toBeVisible();

        const sharedRow = machineRow(teammatePage, "Shared build box");
        await expect(sharedRow).toBeVisible();
        await expect(sharedRow.getByText(t("runtimeSharingMembers"), { exact: true })).toBeVisible();
        await expect(sharedRow.getByRole("button", { name: t("runtimeMachineActionsNamed", { name: "Shared build box" }) })).toHaveCount(0);
        expect((await browseStatus(teammatePage, owner.id, daemon.runtimeId)).status).toBe(200);
      });

      await test.step("Workspace owners see every machine with its member count", async () => {
        await page.goto(`/${owner.slug}/runtimes`);
        const row = machineRow(page, "Shared build box");
        await expect(row.getByText(t("runtimeSharingMembersCount", { count: 1 }), { exact: true })).toBeVisible();
        await expect(row.getByRole("button", { name: t("runtimeMachineActionsNamed", { name: "Shared build box" }) })).toBeVisible();
      });
    });
  } finally {
    await machineOwnerContext.close();
    await teammateContext.close();
  }
});
