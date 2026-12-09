import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { expectDualThemeA11y, setThemeMode } from "./support/a11y";
import { account, verifyEmail } from "./support/browser";
import { workspace, write } from "./support/work";

/** Lets a page finish the reads it starts on load, so a refused read is seen before the next navigation. */
async function settle(page: Page) {
  await page.waitForLoadState("networkidle", { timeout: 10_000 }).catch(() => undefined);
}

async function seed(page: Page, workspaceId: string, path: string, data: object) {
  const response = await write(page, "POST", path, workspaceId, data);
  expect(response.status(), path).toBe(201);
  return await response.json() as { id: string; identifier?: string };
}

test("a guest works only in the projects they were invited to and never involves agents", async ({ page, browser, baseURL }) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);
  const portal = await seed(page, owner.id, "/api/projects", { name: "Client Portal" });
  const roadmap = await seed(page, owner.id, "/api/projects", { name: "Internal Roadmap" });
  const portalIssue = await seed(page, owner.id, "/api/issues", { title: "Portal login bug", project_id: portal.id });
  await seed(page, owner.id, "/api/issues", { title: "Roadmap secret plan", project_id: roadmap.id });
  await seed(page, owner.id, "/api/issues", { title: "Workspace chores" });
  await seed(page, owner.id, "/api/docs", { title: "Portal handbook", content: "Steps", project_id: portal.id });
  await seed(page, owner.id, "/api/docs", { title: "Company wiki", content: "Internal" });
  const agent = await seed(page, owner.id, "/api/agents", { name: "Builder" });

  // The owner invites a guest to one project.
  const guest = account();
  await page.goto(`/${owner.slug}/settings/members`);
  await page.getByRole("button", { name: t("membersInviteAction"), exact: true }).click();
  const invite = page.getByRole("dialog", { name: t("inviteDialogTitle"), exact: true });
  await invite.getByLabel(t("inviteEmailLabel"), { exact: true }).fill(guest.email);
  await invite.getByLabel(t("inviteRoleLabel"), { exact: true }).selectOption("guest");
  await expect(invite.getByText(t("guestInviteHint"), { exact: true })).toBeVisible();
  await invite.getByRole("button", { name: t("inviteCreateSubmit"), exact: true }).click();
  await expect(invite.getByText(t("guestProjectsRequired"), { exact: true })).toBeVisible();
  await invite.getByRole("checkbox", { name: "Client Portal", exact: true }).check();
  await expectDualThemeA11y(page, "Guest invite dialog");
  await setThemeMode(page, "light");
  await invite.getByRole("button", { name: t("inviteCreateSubmit"), exact: true }).click();
  const created = page.getByRole("dialog", { name: t("inviteDialogCreatedTitle"), exact: true });
  const inviteUrl = (await created.locator("code").innerText()).trim();
  await created.getByRole("button", { name: t("close"), exact: true }).click();

  const guestContext = await browser.newContext({ baseURL });
  try {
    const guestPage = await guestContext.newPage();
    const forbidden: string[] = [];
    guestPage.on("response", response => {
      const path = new URL(response.url()).pathname;
      if (response.status() === 403 && path.startsWith("/api/")) forbidden.push(`${response.request().method()} ${path}`);
    });
    const invitePath = new URL(inviteUrl).pathname;
    await guestPage.goto(invitePath);
    await guestPage.getByRole("button", { name: t("inviteLoginToJoin"), exact: true }).click();
    await verifyEmail(guestPage, guest.email);
    await expect(guestPage).toHaveURL(invitePath);
    await guestPage.getByRole("button", { name: t("inviteJoinWorkspace"), exact: true }).click();
    await expect(guestPage).toHaveURL(`/${owner.slug}/issues`);

    // The shell keeps the guest's work and leaves out members' tools.
    const nav = guestPage.getByRole("navigation", { name: t("workspaceNav"), exact: true });
    await expect(nav.getByRole("link")).toHaveCount(4);
    await expect(nav.getByRole("link", { name: t("navChats"), exact: true })).toHaveCount(0);
    await expect(guestPage.getByRole("button", { name: t("quickChatLauncher") })).toHaveCount(0);

    // Only the granted project's work is visible.
    await expect(guestPage.getByRole("link", { name: "Portal login bug", exact: true })).toBeVisible();
    await expect(guestPage.getByText("Roadmap secret plan")).toHaveCount(0);
    await expect(guestPage.getByText("Workspace chores")).toHaveCount(0);

    // New issues land in the guest's project and go to people only.
    await guestPage.getByRole("button", { name: t("issueNew"), exact: true }).click();
    const create = guestPage.getByRole("dialog", { name: t("issueNew"), exact: true });
    await create.getByLabel(t("issueTitle"), { exact: true }).fill("Guest feedback");
    await expect(create.getByRole("button", { name: t("projects"), exact: true })).toContainText("Client Portal");
    await create.getByRole("button", { name: t("issueAssignee"), exact: true }).click();
    await expect(create.getByRole("menu", { name: t("issueAssignee"), exact: true }).getByRole("menuitemradio", { name: /Builder/u })).toHaveCount(0);
    await guestPage.keyboard.press("Escape");
    const posted = guestPage.waitForResponse(response => new URL(response.url()).pathname === "/api/issues" && response.request().method() === "POST");
    await create.getByRole("button", { name: t("issueCreate"), exact: true }).click();
    expect((await posted).status()).toBe(201);
    await expect(guestPage.getByRole("link", { name: "Guest feedback", exact: true })).toBeVisible();

    await guestPage.goto(`/${owner.slug}/issues/${portalIssue.identifier}`);
    await expect(guestPage.getByRole("heading", { name: "Portal login bug" })).toBeVisible();
    await expect(guestPage.getByRole("heading", { name: t("runLogs") })).toHaveCount(0);
    const composer = guestPage.locator('[data-main-composer="true"] textarea');
    await composer.fill("Thanks, this works now");
    await composer.press("Control+Enter");
    await expect(guestPage.getByText("Thanks, this works now")).toBeVisible();
    await settle(guestPage);
    await expectDualThemeA11y(guestPage, "Guest issue detail");
    await setThemeMode(guestPage, "light");

    await guestPage.goto(`/${owner.slug}/projects`);
    await expect(guestPage.getByRole("link", { name: "Client Portal" })).toBeVisible();
    await expect(guestPage.getByText("Internal Roadmap")).toHaveCount(0);
    await settle(guestPage);
    for (const tab of ["", "?tab=overview", "?tab=docs", "?tab=activity"]) {
      await guestPage.goto(`/${owner.slug}/projects/${portal.id}${tab}`);
      await expect(guestPage.getByRole("heading", { name: "Client Portal" })).toBeVisible();
      await settle(guestPage);
    }
    await guestPage.goto(`/${owner.slug}/my-issues`);
    await expect(guestPage.getByRole("navigation", { name: t("tasksNav"), exact: true })).toBeVisible();
    await settle(guestPage);
    await guestPage.goto(`/${owner.slug}/docs`);
    await expect(guestPage.getByText("Portal handbook").first()).toBeVisible();
    await expect(guestPage.getByText("Company wiki")).toHaveCount(0);
    await settle(guestPage);
    // A guest's new document lands in their project.
    const newDoc = guestPage.waitForResponse(response => new URL(response.url()).pathname === "/api/docs" && response.request().method() === "POST");
    await guestPage.getByRole("button", { name: t("docsCreateMenu"), exact: true }).click();
    await guestPage.getByRole("menuitem", { name: t("docsNewDoc"), exact: true }).click();
    const createdDoc = await newDoc;
    expect(createdDoc.status()).toBe(201);
    expect((await createdDoc.json() as { project_id: string | null }).project_id).toBe(portal.id);
    await guestPage.goto(`/${owner.slug}/inbox`);
    await expect(guestPage.getByRole("navigation", { name: t("tasksNav"), exact: true })).toBeVisible();
    await settle(guestPage);
    expect(forbidden, "guest pages request only what a guest may read").toEqual([]);

    // The server refuses agent work from a guest.
    const mention = await write(guestPage, "POST", `/api/issues/${portalIssue.id}/comments`, owner.id,
      { body: `[@Builder](mention://agent/${agent.id}) take a look` });
    expect(mention.status()).toBe(403);
    expect((await mention.json() as { error: { code: string } }).error.code).toBe("guest_mention_forbidden");
    const assign = await write(guestPage, "POST", "/api/issues", owner.id,
      { title: "Delegate", project_id: portal.id, assignee: { type: "agent", id: agent.id } });
    expect((await assign.json() as { error: { code: string } }).error.code).toBe("guest_agent_forbidden");
    const chats = await guestPage.request.get("/api/chats", { headers: { "X-Workspace-ID": owner.id } });
    expect(chats.status()).toBe(403);

    // The owner opens another project to the guest, then promotes them.
    await page.goto(`/${owner.slug}/settings/members`);
    const row = page.getByRole("row").filter({ hasText: guest.email });
    await expect(row.getByText(t("memberGuestProjectCount", { count: 1 }), { exact: true })).toBeVisible();
    const guestName = guest.email.split("@")[0]!;
    await row.getByRole("button", { name: t("memberEditGuestProjectsNamed", { name: guestName }), exact: true }).click();
    const access = page.getByRole("dialog", { name: t("guestProjectsDialogTitle", { name: guestName }), exact: true });
    await access.getByRole("checkbox", { name: "Internal Roadmap", exact: true }).check();
    await expectDualThemeA11y(page, "Guest projects dialog");
    await setThemeMode(page, "light");
    await access.getByRole("button", { name: t("save"), exact: true }).click();
    await expect(row.getByText(t("memberGuestProjectCount", { count: 2 }), { exact: true })).toBeVisible();

    await guestPage.goto(`/${owner.slug}/projects`);
    await expect(guestPage.getByRole("link", { name: "Internal Roadmap" })).toBeVisible();

    await row.locator("select").selectOption("member");
    await expect(row.locator("select")).toHaveValue("member");
    await guestPage.goto(`/${owner.slug}/issues`);
    await expect(guestPage.getByRole("navigation", { name: t("workspaceNav"), exact: true })
      .getByRole("link", { name: t("navChats"), exact: true })).toBeVisible();
    await expect(guestPage.getByRole("link", { name: "Workspace chores", exact: true })).toBeVisible();
  } finally {
    await guestContext.close();
  }
});
