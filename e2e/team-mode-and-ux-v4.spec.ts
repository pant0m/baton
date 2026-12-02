import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { account, verifyEmail } from "./support/browser";
import { workspace } from "./support/work";

test("team invites, member role management, shared topics, and AUTO mode work across workspace members", async ({ page, browser, baseURL }) => {
  const owner = await workspace(page);
  const teammate = account();

  // 1. Owner invites a teammate by email from settings/members.
  await page.goto(`/${owner.slug}/settings/members`);
  await expect(page.getByRole("heading", { name: t("settingsNavMembers"), exact: true })).toBeVisible();
  await page.getByRole("button", { name: t("membersInviteAction"), exact: true }).click();

  const dialog = page.getByRole("dialog", { name: t("inviteDialogTitle"), exact: true });
  await dialog.getByLabel(t("inviteEmailLabel"), { exact: true }).fill(teammate.email);
  await dialog.getByRole("button", { name: t("inviteCreateSubmit"), exact: true }).click();

  const createdDialog = page.getByRole("dialog", { name: t("inviteDialogCreatedTitle"), exact: true });
  await expect(createdDialog).toBeVisible();
  const inviteUrl = (await createdDialog.locator("code").innerText()).trim();
  expect(inviteUrl).toContain("/invite/");
  await createdDialog.getByRole("button", { name: t("close"), exact: true }).click();
  await expect(page.getByText(teammate.email, { exact: true })).toBeVisible();

  // 2. Teammate opens the invite link in an isolated session, signs up, and joins the workspace.
  const otherContext = await browser.newContext({ baseURL });
  try {
    const memberPage = await otherContext.newPage();
    const invitePath = new URL(inviteUrl).pathname;
    await memberPage.goto(invitePath);
    await expect(memberPage.getByRole("heading", { name: t("inviteAcceptHeading", { workspace: owner.name }), exact: true })).toBeVisible();

    await memberPage.getByRole("button", { name: t("inviteLoginToJoin"), exact: true }).click();
    await expect(memberPage).toHaveURL(
      `/login?next=${encodeURIComponent(invitePath)}&email=${encodeURIComponent(teammate.email)}`,
    );
    await expect(memberPage.getByLabel(t("email"), { exact: true })).toHaveValue(teammate.email);
    await verifyEmail(memberPage, teammate.email);
    await expect(memberPage).toHaveURL(invitePath);

    await memberPage.getByRole("button", { name: t("inviteJoinWorkspace"), exact: true }).click();
    await expect(memberPage).toHaveURL(`/${owner.slug}/issues`);

    // 3. Owner sees the teammate in Members settings and promotes their role from member to admin.
    await page.reload();
    const memberRow = page.getByRole("row").filter({ hasText: teammate.email });
    await expect(memberRow).toBeVisible();
    const roleSelect = memberRow.locator("select");
    await expect(roleSelect).toHaveValue("member");
    await roleSelect.selectOption("admin");
    await expect(roleSelect).toHaveValue("admin");

    await page.reload();
    await expect(page.getByRole("row").filter({ hasText: teammate.email }).locator("select")).toHaveValue("admin");

    // 4. Owner creates a workspace-shared topic and a private topic; toggles AUTO mode on the shared topic.
    await page.goto(`/${owner.slug}/chats`);
    await page.getByRole("button", { name: t("chatNew"), exact: true }).first().click();
    await page.getByRole("button", { name: t("chatQuickPickerAdvanced"), exact: true }).click();
    const newSharedDialog = page.getByRole("dialog", { name: t("chatCreateTitle"), exact: true });
    await newSharedDialog.getByLabel(t("chatCreateTitleLabel"), { exact: true }).fill("Shared Sprint Kickoff");
    await newSharedDialog.getByRole("radio", { name: new RegExp(t("chatVisibilityWorkspace")) }).check();
    await newSharedDialog.getByRole("button", { name: t("chatCreateSubmit"), exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/${owner.slug}/chats/`));
    await expect(page.getByText(t("chatVisibilityWorkspaceBadge"), { exact: true }).first()).toBeVisible();

    // AUTO mode is switched from the composer's add menu and shows as a chip while it is on.
    const autoChip = (target: typeof page) => target.getByRole("button", { name: new RegExp(`^${t("chatAutoModeOn")}`, "u") });
    await page.getByRole("button", { name: t("chatComposerAdd"), exact: true }).click();
    const autoItem = page.getByRole("menuitemcheckbox", { name: t("chatAutoMenu"), exact: true });
    await expect(autoItem).toHaveAttribute("aria-checked", "false");
    await autoItem.click();
    await expect(autoChip(page)).toBeVisible();
    await page.reload();
    await expect(autoChip(page)).toBeVisible();

    // Owner also creates a private topic that must remain invisible to teammates.
    await page.goto(`/${owner.slug}/chats`);
    await page.getByRole("button", { name: t("chatNew"), exact: true }).first().click();
    await page.getByRole("button", { name: t("chatQuickPickerAdvanced"), exact: true }).click();
    const newPrivateDialog = page.getByRole("dialog", { name: t("chatCreateTitle"), exact: true });
    await newPrivateDialog.getByLabel(t("chatCreateTitleLabel"), { exact: true }).fill("Owner Private Notes");
    await newPrivateDialog.getByRole("button", { name: t("chatCreateSubmit"), exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/${owner.slug}/chats/`));

    // 5. Teammate sees the shared topic under Chats & workspace filter, and never sees the private topic.
    await memberPage.goto(`/${owner.slug}/chats`);
    await expect(memberPage.getByText("Shared Sprint Kickoff")).toBeVisible();
    await expect(memberPage.getByText("Owner Private Notes")).toHaveCount(0);

    // The list filters are folded away until asked for.
    await memberPage.getByRole("button", { name: t("chatFilters"), exact: true }).click();
    await memberPage.getByRole("button", { name: t("chatVisibilityWorkspace"), exact: true }).click();
    await expect(memberPage.getByText("Shared Sprint Kickoff")).toBeVisible();
    await memberPage.getByText("Shared Sprint Kickoff").click();
    await expect(autoChip(memberPage)).toBeVisible();
  } finally {
    await otherContext.close();
  }
});

test("compact setup banner, AI setup prompt, collapsible columns, and empty-state Chief shortcut work", async ({ page }) => {
  const owner = await workspace(page);
  await page.goto(`/${owner.slug}/issues`);

  // 1. Setup guide starts compact and opens ConnectRuntimeDialog with AI assistant setup token generator.
  const guide = page.getByRole("group", { name: t("guideTitle") });
  await expect(guide).toBeVisible();
  await expect(guide.getByRole("button", { name: t("guideExpand"), exact: true })).toHaveAttribute("aria-expanded", "false");

  await guide.getByRole("button", { name: t("guideCompactActionRuntime"), exact: true }).click();
  const connectDialog = page.getByRole("dialog", { name: t("runtimeConnect"), exact: true });
  await expect(connectDialog).toBeVisible();
  await connectDialog.getByText(t("runtimeAiSetupTitle"), { exact: true }).click();
  await connectDialog.getByRole("button", { name: t("runtimeAiSetupGenerate"), exact: true }).click();
  const promptPre = connectDialog.locator("pre").first();
  await expect(promptPre).toContainText("BATON_SETUP_TOKEN=bat_setup_");
  await expect(promptPre).toContainText("baton setup --setup-token");
  await connectDialog.getByRole("button", { name: t("close"), exact: true }).click();

  // 2. Kanban columns collapse into narrow vertical strips and expand back.
  const todoColumn = page.locator('[data-issue-column="todo"]');
  await expect(todoColumn).toBeVisible();
  await todoColumn.getByRole("button", { name: t("issueColumnCollapse", { name: t("statusTodo") }), exact: true }).click();
  await expect(todoColumn).toHaveAttribute("data-collapsed", "true");
  await todoColumn.getByRole("button", { name: t("issueColumnExpand", { name: t("statusTodo") }), exact: true }).click();
  await expect(todoColumn).not.toHaveAttribute("data-collapsed", "true");

  // 3. Projects empty state includes the Chief shortcut that opens Quick Chat prefilled for Chief of Staff.
  await page.goto(`/${owner.slug}/projects`);
  await page.getByRole("button", { name: t("emptyAskChiefCreate", { name: t("chiefDefaultName") }), exact: true }).click();
  const drawer = page.getByRole("region", { name: t("quickChatTitle"), exact: true });
  await expect(drawer).toBeVisible();
  const composer = drawer.getByLabel(t("chatComposerLabel"), { exact: true });
  await expect(composer).not.toHaveValue("");
});
