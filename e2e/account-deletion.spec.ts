import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { expectDualThemeA11y, setThemeMode } from "./support/a11y";
import { verifyEmail } from "./support/browser";
import { joinAsMember } from "./support/member";
import { openSettings } from "./support/settings";
import { workspace, write } from "./support/work";

test("a sole owner resolves the blocker, deletes the account with an emailed code, and is signed out", async ({ page, browser, baseURL }) => {
  const owner = await workspace(page);
  const teammate = await browser.newContext({ baseURL });
  try {
    const teammatePage = await teammate.newPage();
    const bob = await joinAsMember(teammatePage, owner);
    const created = await write(page, "POST", "/api/workspaces", owner.id, { name: "Solo Lab", slug: `${owner.slug}-solo` });
    expect(created.status()).toBe(201);

    await page.goto(`/${owner.slug}/issues`);
    const settings = await openSettings(page, "settingsProfile");
    const openDeletion = settings.getByRole("button", { name: t("accountDeletionTitle"), exact: true });
    const dialog = page.getByRole("dialog", { name: t("accountDeletionTitle"), exact: true });
    const confirm = dialog.getByRole("button", { name: t("accountDeletionConfirm"), exact: true });

    // Bob is only a member, so leaving would strand the team workspace without an owner.
    await openDeletion.click();
    await expect(dialog.getByText(t("accountDeletionBlocked"), { exact: true })).toBeVisible();
    await expect(dialog.getByRole("list", { name: t("accountDeletionBlockedWorkspaces"), exact: true })
      .getByText(owner.name, { exact: true })).toBeVisible();
    await expect(confirm).toBeDisabled();
    await expectDualThemeA11y(page, "Account deletion blocked dialog");
    await setThemeMode(page, "light");
    await dialog.getByRole("button", { name: t("cancel"), exact: true }).click();
    await expect(dialog).toBeHidden();

    const promoted = await write(page, "PATCH", `/api/members/${bob.id}`, owner.id, { role: "owner" });
    expect(promoted.status()).toBe(200);

    await openDeletion.click();
    await expect(dialog.getByRole("list", { name: t("accountDeletionWorkspacesToDelete"), exact: true })
      .getByText("Solo Lab", { exact: true })).toBeVisible();
    await expect(dialog.getByRole("list", { name: t("accountDeletionWorkspacesToLeave"), exact: true })
      .getByText(owner.name, { exact: true })).toBeVisible();
    const sendCode = dialog.getByRole("button", { name: t("sendCode"), exact: true });
    await expect(sendCode).toBeDisabled();
    await dialog.getByLabel(t("accountDeletionEmail", { email: owner.email }), { exact: true }).fill(owner.email);
    await sendCode.click();
    await expect(dialog.getByText(t("devCode", { code: "888888" }), { exact: true })).toBeVisible();
    await dialog.getByLabel(t("verificationCode"), { exact: true }).fill("888888");
    await expectDualThemeA11y(page, "Account deletion confirmation dialog");
    await setThemeMode(page, "light");

    const session = (await page.context().cookies()).find(cookie => cookie.name === "baton_session");
    if (!session) throw new Error("Missing session cookie");
    const deleted = page.waitForResponse(response => new URL(response.url()).pathname === "/api/me/deletion"
      && response.request().method() === "POST");
    await confirm.click();
    expect((await deleted).status()).toBe(200);
    await expect(page).toHaveURL("/login");
    expect((await page.request.get("/api/me")).status()).toBe(401);

    // The deleted session stays refused even when its cookie is replayed.
    const replay = await browser.newContext({ baseURL });
    try {
      await replay.addCookies([session]);
      expect((await replay.request.get("/api/me")).status()).toBe(401);
    } finally {
      await replay.close();
    }

    // Bob keeps the team workspace; the deleted account is no longer one of its members.
    const members = await teammatePage.request.get("/api/members", { headers: { "X-Workspace-ID": owner.id } });
    expect(members.status()).toBe(200);
    const { members: list } = await members.json() as { members: { email: string }[] };
    expect(list.map(member => member.email)).toEqual([bob.email]);
  } finally {
    await teammate.close();
  }

  // The email address is free again and signs up as a new account.
  await verifyEmail(page, owner.email);
  await expect(page).toHaveURL("/onboarding");
});
