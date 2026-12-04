import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { workspace, write } from "./support/work";

test("project progress trend, private quick actions, and project folders end-to-end", async ({ page, browser, baseURL }) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);

  // Create two workspace projects and one private project.
  const alphaRes = await write(page, "POST", "/api/projects", owner.id, { name: "Alpha" });
  expect(alphaRes.status()).toBe(201);
  const alpha = await alphaRes.json() as { id: string; name: string };

  const betaRes = await write(page, "POST", "/api/projects", owner.id, { name: "Beta" });
  expect(betaRes.status()).toBe(201);
  const beta = await betaRes.json() as { id: string; name: string };

  const secretRes = await write(page, "POST", "/api/projects", owner.id, { name: "Secret", visibility: "private" });
  expect(secretRes.status()).toBe(201);
  const secret = await secretRes.json() as { id: string };

  // Seed issues in Alpha so weekly progress trend has non-zero scope and completed counts.
  const issue1Res = await write(page, "POST", "/api/issues", owner.id, {
    title: "Ship API",
    project_id: alpha.id,
    status_key: "done",
  });
  expect(issue1Res.status()).toBe(201);
  const issue2Res = await write(page, "POST", "/api/issues", owner.id, {
    title: "Write docs",
    project_id: alpha.id,
    status_key: "todo",
  });
  expect(issue2Res.status()).toBe(201);
  const issue2 = await issue2Res.json() as { id: string; identifier: string };

  // 1. Project progress trend endpoint & lazily loaded SVG chart on project page.
  const progressRes = await page.request.get(`/api/projects/${alpha.id}/progress`, {
    headers: { "X-Workspace-ID": owner.id },
  });
  expect(progressRes.status()).toBe(200);
  const progressPayload = await progressRes.json() as {
    points: { week_start: string; scope: number; completed: number }[];
  };
  expect(progressPayload.points).toHaveLength(26);
  expect(progressPayload.points.at(-1)).toMatchObject({ scope: 2, completed: 1 });

  await page.goto(`/${owner.slug}/projects/${alpha.id}`);
  const sidebar = page.getByRole("complementary", { name: t("projectDetails") });
  await expect(sidebar.getByRole("img", { name: t("projectProgressTrendAria") })).toBeVisible({ timeout: 10_000 });
  await expect(sidebar.getByText(t("projectProgressForecastUnavailable"))).toBeVisible();

  // 2. Owner creates a workspace quick action in Settings -> Quick Actions.
  await page.goto(`/${owner.slug}/settings/quick-actions`);
  await page.getByRole("button", { name: t("quickActionCreateButton") }).first().click();
  const ownerQaDialog = page.getByRole("dialog", { name: t("quickActionDialogCreateTitle") });
  await ownerQaDialog.getByLabel(t("quickActionNameLabel")).fill("Workspace Audit");
  await ownerQaDialog.getByLabel(t("quickActionPromptLabel")).fill("Audit workspace changes.");
  await ownerQaDialog.getByRole("button", { name: t("save") }).click();
  await expect(ownerQaDialog).toBeHidden({ timeout: 10_000 });
  await expect(page.getByRole("list", { name: t("quickActionsSectionWorkspace") }).getByText("Workspace Audit")).toBeVisible();

  // 3. Owner creates a project folder, groups by folder, moves Alpha via menu, toggles collapse.
  await page.goto(`/${owner.slug}/projects`);
  await expect(page.getByRole("link", { name: "Alpha", exact: true })).toBeVisible();
  await page.getByRole("button", { name: t("projectFolderCreate") }).click();
  const folderCreateDialog = page.getByRole("dialog", { name: t("projectFolderCreate") });
  await folderCreateDialog.getByLabel(t("projectFolderNameLabel")).fill("Core");
  await folderCreateDialog.getByRole("button", { name: t("save") }).click();
  await expect(folderCreateDialog).toBeHidden({ timeout: 10_000 });

  const coreGroup = page.getByRole("region", { name: "Core" });
  const noFolderGroup = page.getByRole("region", { name: t("projectFolderNone") });
  await expect(coreGroup).toBeVisible();
  await expect(noFolderGroup.getByRole("link", { name: "Alpha", exact: true })).toBeVisible();

  // Move Alpha into Core via row menu -> Move to folder -> Core.
  const alphaRow = noFolderGroup.getByRole("row", { name: /Alpha/ });
  await alphaRow.getByRole("button", { name: t("projectRowActionsNamed", { name: "Alpha" }) }).click();
  await page.getByRole("menuitem", { name: t("projectActionMoveToFolder") }).click();
  await page.getByRole("menuitemradio", { name: "Core" }).click();
  await expect(coreGroup.getByRole("link", { name: "Alpha", exact: true })).toBeVisible({ timeout: 10_000 });

  // Collapse and expand Core folder group.
  const collapseBtn = coreGroup.getByRole("button", { name: "Core", exact: true });
  await collapseBtn.click();
  await expect(collapseBtn).toHaveAttribute("aria-expanded", "false");
  await expect(coreGroup.getByRole("link", { name: "Alpha", exact: true })).toHaveCount(0);
  await collapseBtn.click();
  await expect(collapseBtn).toHaveAttribute("aria-expanded", "true");
  await expect(coreGroup.getByRole("link", { name: "Alpha", exact: true })).toBeVisible();

  // Join a regular member in a second browser context to verify permissions and isolation.
  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    await joinAsMember(memberPage, owner);

    // Private project progress returns 404 to non-member.
    const deniedProgress = await memberPage.request.get(`/api/projects/${secret.id}/progress`, {
      headers: { "X-Workspace-ID": owner.id },
    });
    expect(deniedProgress.status()).toBe(404);

    // Member creates their own private quick action; workspace action stays read-only.
    await memberPage.goto(`/${owner.slug}/settings/quick-actions`);
    await expect(memberPage.getByRole("list", { name: t("quickActionsSectionWorkspace") }).getByText("Workspace Audit")).toBeVisible();
    await expect(memberPage.getByRole("button", { name: t("quickActionEditNamed", { name: "Workspace Audit" }) })).toHaveCount(0);

    await memberPage.getByRole("button", { name: t("quickActionCreateButton") }).first().click();
    const memberQaDialog = memberPage.getByRole("dialog", { name: t("quickActionDialogCreateTitle") });
    await expect(memberQaDialog.getByLabel(t("quickActionVisibilityLabel"))).toBeDisabled();
    await memberQaDialog.getByLabel(t("quickActionNameLabel")).fill("Member Personal Check");
    await memberQaDialog.getByLabel(t("quickActionPromptLabel")).fill("Summarize my open review items.");
    await memberQaDialog.getByRole("button", { name: t("save") }).click();
    await expect(memberQaDialog).toBeHidden({ timeout: 10_000 });

    const memberMineList = memberPage.getByRole("list", { name: t("quickActionsSectionMine") });
    await expect(memberMineList.getByText("Member Personal Check")).toBeVisible();
    await expect(memberMineList.getByRole("button", { name: t("quickActionEditNamed", { name: "Member Personal Check" }) })).toBeVisible();

    // Member can run their own private quick action from an issue page.
    await memberPage.goto(`/${owner.slug}/issues/${issue2.identifier}`);
    await memberPage.getByRole("button", { name: "Member Personal Check" }).click();
    await expect(memberPage.getByRole("status").filter({ hasText: "Member Personal Check" })).toBeVisible({ timeout: 10_000 });

    // Owner cannot see the member's private quick action in settings or on the issue page.
    await page.goto(`/${owner.slug}/settings/quick-actions`);
    await expect(page.getByText("Workspace Audit")).toBeVisible();
    await expect(page.getByText("Member Personal Check")).toHaveCount(0);

    // Member cannot create folders, but can move Beta into Core via project properties.
    await memberPage.goto(`/${owner.slug}/projects`);
    await expect(memberPage.getByRole("link", { name: "Beta", exact: true })).toBeVisible();
    await expect(memberPage.getByRole("button", { name: t("projectFolderCreate") })).toHaveCount(0);

    await memberPage.goto(`/${owner.slug}/projects/${beta.id}`);
    const memberSidebar = memberPage.getByRole("complementary", { name: t("projectDetails") });
    await memberSidebar.getByRole("button", { name: t("projectInlineFolderAria") }).click();
    await memberPage.getByRole("menuitemradio", { name: "Core" }).click();
    await expect(memberSidebar.getByRole("button", { name: t("projectInlineFolderAria") })).toHaveAttribute("aria-description", "Core");

    // Owner renames Core -> Platform, then deletes Platform; projects move back to No folder.
    await page.goto(`/${owner.slug}/projects`);
    // Folder grouping is remembered from the owner's earlier visit to this list.
    await expect(page.getByRole("button", { name: t("projectGroupFolder"), exact: true })).toHaveAttribute("aria-pressed", "true");
    const ownerCoreGroup = page.getByRole("region", { name: "Core" });
    await expect(ownerCoreGroup.getByRole("link", { name: "Beta", exact: true })).toBeVisible();
    await ownerCoreGroup.getByRole("button", { name: t("projectFolderActionsNamed", { name: "Core" }) }).click();
    await page.getByRole("menuitem", { name: t("projectFolderRename") }).click();
    const renameDialog = page.getByRole("dialog", { name: t("projectFolderRename") });
    await renameDialog.getByLabel(t("projectFolderNameLabel")).fill("Platform");
    await renameDialog.getByRole("button", { name: t("save") }).click();
    await expect(renameDialog).toBeHidden({ timeout: 10_000 });

    const platformGroup = page.getByRole("region", { name: "Platform" });
    await expect(platformGroup).toBeVisible();
    await platformGroup.getByRole("button", { name: t("projectFolderActionsNamed", { name: "Platform" }) }).click();
    await page.getByRole("menuitem", { name: t("projectFolderDelete") }).click();
    const confirmDelete = page.getByRole("dialog", { name: t("projectFolderConfirmDelete") });
    await confirmDelete.getByRole("button", { name: t("projectFolderConfirmDelete") }).click();
    await expect(confirmDelete).toBeHidden({ timeout: 10_000 });
    await expect(page.getByRole("region", { name: "Platform" })).toHaveCount(0);
    await expect(page.getByRole("link", { name: "Alpha", exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "Beta", exact: true })).toBeVisible();
  } finally {
    await memberContext.close();
  }
});
