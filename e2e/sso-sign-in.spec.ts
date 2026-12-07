import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { expectDualThemeA11y, setThemeMode } from "./support/a11y";
import { joinAsMember } from "./support/member";
import { openSettings, settingsContent } from "./support/settings";
import { workspace, write } from "./support/work";

test("a failed sign-in lands on the sign-in page with an explanation and a way to retry", async ({ page }) => {
  // The e2e server configures no identity provider, so starting one fails at the server.
  await page.goto("/api/auth/oauth/oidc/start?next=%2Facme%2Fissues");
  await expect(page).toHaveURL("/login?error=not_configured&next=%2Facme%2Fissues");
  await expect(page.getByText(t("loginErrorNotConfigured"), { exact: true })).toBeVisible();
  await expect(page.getByLabel(t("email"), { exact: true })).toBeVisible();
  await expect(page.locator("body")).not.toContainText("not_configured");

  // A callback without the state cookie from its own start is refused the same way.
  await page.goto("/api/auth/oauth/oidc/callback?code=x&state=forged");
  await expect(page).toHaveURL("/login?error=state_invalid");
  await expect(page.getByText(t("loginErrorStateInvalid"), { exact: true })).toBeVisible();

  // A code this client does not know still gets an explanation.
  await page.goto("/login?error=a_code_from_a_newer_server");
  await expect(page.getByText(t("loginErrorGeneric"), { exact: true })).toBeVisible();
  await expectDualThemeA11y(page, "Sign-in page with a failed sign-in");
});

test("an owner signs a member out everywhere after confirming the consequence", async ({ page, browser, baseURL }) => {
  const owner = await workspace(page);
  const teammate = await browser.newContext({ baseURL });
  try {
    const teammatePage = await teammate.newPage();
    const member = await joinAsMember(teammatePage, owner);

    await page.goto(`/${owner.slug}/issues`);
    await openSettings(page, "settingsNavMembers");
    const members = settingsContent(page, "settingsNavMembers");
    await members.getByRole("button", { name: t("memberSignOutNamed", { name: member.name }), exact: true }).click();
    const dialog = page.getByRole("dialog", { name: t("memberConfirmSignOut"), exact: true });
    await expect(dialog.getByText(t("memberSignOutWarning", { name: member.name }), { exact: true })).toBeVisible();
    await expectDualThemeA11y(page, "Sign out everywhere confirmation");
    await setThemeMode(page, "light");
    const confirm = dialog.getByRole("button", { name: t("memberSignOut"), exact: true });

    // The teammate also owns the workspace they created at sign-up, which the owner does not administer.
    await confirm.click();
    await expect(dialog.getByText(t("errorMemberInUnmanagedWorkspace"), { exact: true })).toBeVisible();
    const mine = await teammatePage.request.get("/api/me");
    expect(mine.status()).toBe(200);
    const { workspaces } = await mine.json() as { workspaces: { id: string; slug: string }[] };
    const own = workspaces.find(item => item.id !== owner.id);
    if (!own) throw new Error("The teammate's own workspace is missing");
    expect((await write(teammatePage, "DELETE", "/api/workspace", own.id, { confirm_slug: own.slug })).status()).toBe(200);

    await confirm.click();
    await expect(dialog).toBeHidden();
    await expect(members.getByText(t("memberSignOutDone", { name: member.name }), { exact: true })).toBeVisible();

    // The member is signed out but still listed; the owner keeps working.
    await teammatePage.reload();
    await expect(teammatePage).toHaveURL(/\/login\?next=/);
    expect((await teammatePage.request.get("/api/me")).status()).toBe(401);
    await expect(members.getByText(member.email, { exact: true })).toBeVisible();
    expect((await page.request.get("/api/me")).status()).toBe(200);
  } finally {
    await teammate.close();
  }
});
