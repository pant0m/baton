import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { workspace, write } from "./support/work";

test("archive/restore a project, pause autopilots, enforce 409 guard, and toggle project subscription", async ({ page, browser, baseURL }) => {
  const owner = await workspace(page);

  const createdProj = await write(page, "POST", "/api/projects", owner.id, { name: "Roadmap" });
  expect(createdProj.status()).toBe(201);
  const project = await createdProj.json() as { id: string; name: string };

  const createdAP = await write(page, "POST", "/api/autopilots", owner.id, {
    name: "Roadmap Sync",
    trigger_kind: "webhook",
    enabled: true,
    project_id: project.id,
    issue_title_template: "Synced",
  });
  expect(createdAP.status()).toBe(201);
  const autopilot = await createdAP.json() as { id: string };

  // Join a second member who subscribes to the project so we can verify subscriber count and inbox delivery.
  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    await joinAsMember(memberPage, owner);
    await memberPage.goto(`/${owner.slug}/projects/${project.id}`);
    const memberSub = memberPage.getByRole("button", { name: t("projectSubscribe") });
    await expect(memberSub).toBeVisible();
    await expect(memberSub).toContainText("0");
    await memberSub.click();
    const memberSubscribed = memberPage.getByRole("button", { name: t("projectSubscribed") });
    await expect(memberSubscribed).toHaveAttribute("aria-pressed", "true");
    await expect(memberSubscribed).toContainText("1");

    // Owner toggles subscribe on and off on the project page.
    await page.goto(`/${owner.slug}/projects/${project.id}`);
    const ownerSub = page.getByRole("button", { name: t("projectSubscribe") });
    await expect(ownerSub).toContainText("1");
    await ownerSub.click();
    const ownerSubscribed = page.getByRole("button", { name: t("projectSubscribed") });
    await expect(ownerSubscribed).toContainText("2");
    await ownerSubscribed.click();
    await expect(page.getByRole("button", { name: t("projectSubscribe") })).toContainText("1");

    // Owner goes to the projects list and archives Roadmap from the row menu.
    await page.goto(`/${owner.slug}/projects`);
    await expect(page.getByRole("link", { name: "Roadmap", exact: true })).toBeVisible();
    const scopes = page.getByRole("group", { name: t("projectScopeLabel") });
    await expect(scopes.getByRole("button", { name: t("projectScopeArchived") })).toContainText("0");

    await page.getByRole("button", { name: t("projectRowActionsNamed", { name: "Roadmap" }) }).click();
    await page.getByRole("menuitem", { name: t("projectArchive") }).click();

    await expect(page.getByText(t("projectArchivedPausedAutopilots", { count: 1 }))).toBeVisible();
    await expect(page.getByRole("link", { name: "Roadmap", exact: true })).toHaveCount(0);
    await expect(scopes.getByRole("button", { name: t("projectScopeArchived") })).toContainText("1");

    // Switch to Archived scope and open the archived project.
    await scopes.getByRole("button", { name: t("projectScopeArchived") }).click();
    await page.getByRole("link", { name: "Roadmap", exact: true }).click();
    await expect(page.getByText(t("projectArchivedBanner"))).toBeVisible();

    // While archived, creating an issue into the project is refused with 409 project_archived.
    const blocked = await write(page, "POST", "/api/issues", owner.id, {
      title: "Should fail",
      project_id: project.id,
    });
    expect(blocked.status()).toBe(409);
    expect(await blocked.json()).toMatchObject({ error: { code: "project_archived" } });

    // Restore from the archived banner; autopilot remains paused.
    await page.getByRole("button", { name: t("projectRestore") }).click();
    await expect(page.getByText(t("projectArchivedBanner"))).toHaveCount(0);

    const apAfter = await page.request.get(`/api/autopilots/${autopilot.id}`, {
      headers: { "X-Workspace-ID": owner.id },
    });
    expect(apAfter.status()).toBe(200);
    expect(await apAfter.json()).toMatchObject({ enabled: false });

    // Back on Projects list, Roadmap is back in All scope and Archived count is 0.
    await page.goto(`/${owner.slug}/projects`);
    await expect(page.getByRole("link", { name: "Roadmap", exact: true })).toBeVisible();
    await expect(page.getByRole("group", { name: t("projectScopeLabel") }).getByRole("button", { name: t("projectScopeArchived") })).toContainText("0");

    // Subscriber's inbox received project_archived and project_restored items that link to the project.
    await memberPage.goto(`/${owner.slug}/inbox`);
    await expect(memberPage.getByText(t("inboxKindProjectRestored"))).toBeVisible();
    await expect(memberPage.getByText(t("inboxKindProjectArchived"))).toBeVisible();
  } finally {
    await memberContext.close();
  }
});
