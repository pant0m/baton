import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { account, createWorkspace, signUp, verifyEmail } from "./support/browser";
import { openSettings, settingsDialog } from "./support/settings";

test("first run creates a workspace, logs out, and returns to it on login", async ({ page }) => {
  const workspace = account();
  const workspacePath = `/${workspace.slug}`;
  await page.goto("/");
  await expect(page).toHaveURL("/login?next=%2F");
  await verifyEmail(page, workspace.email);
  await createWorkspace(page, workspace);

  await page.getByRole("button", { name: t("logout") }).click();
  await expect(page).toHaveURL("/login");
  await verifyEmail(page, workspace.email);
  await expect(page).toHaveURL(`${workspacePath}/issues`);
  await expect(page.getByRole("button", { name: t("issueBoardView"), exact: true })).toHaveAttribute("aria-pressed", "true");

  await page.getByRole("button", { name: t("logout") }).click();
  await expect(page).toHaveURL("/login");
  const settingsPath = `${workspacePath}/settings/tokens?from=e2e`;
  await page.goto(settingsPath);
  await expect(page).toHaveURL(`/login?next=${encodeURIComponent(settingsPath)}`);
  await verifyEmail(page, workspace.email);
  await expect(page).toHaveURL(settingsPath);
  await expect(page.getByRole("heading", { name: t("tokens"), exact: true })).toBeVisible();
});

test("onboarding previews the first identifier and can seed starter issues on the board", async ({ page }) => {
  const workspace = account();
  await page.goto("/login");
  await verifyEmail(page, workspace.email);
  await expect(page).toHaveURL("/onboarding");
  await page.getByLabel(t("workspaceName"), { exact: true }).fill(workspace.name);
  await expect(page.getByLabel(t("issuePrefix"), { exact: true }))
    .toHaveAccessibleDescription(t("issueIdentifierPreview", { identifier: "ACM-1" }));
  await expect(page.getByLabel(t("starterIssues"), { exact: true })).toBeChecked();
  await createWorkspace(page, workspace, { starterIssues: true });
  const titles = ["starterIssueConnectTitle", "starterIssueAgentTitle", "starterIssueAssignTitle"] as const;
  for (const [index, key] of titles.entries()) {
    await expect(page.getByRole("link", { name: t(key), exact: true }))
      .toHaveAttribute("href", `/${workspace.slug}/issues/ACM-${index + 1}`);
  }
});

test("post-login onboarding roadmap and in-workspace setup guide support dismiss and sidebar reopen", async ({ page }) => {
  const workspace = account();
  await page.goto("/login");
  await verifyEmail(page, workspace.email);
  await expect(page).toHaveURL("/onboarding");
  await expect(page.getByText(t("onboardingSignedInAs", { email: workspace.email }), { exact: true })).toBeVisible();
  await expect(page.getByRole("list", { name: t("onboardingRoadmapLabel") })).toBeVisible();
  await expect(page.getByRole("button", { name: t("logout"), exact: true })).toBeVisible();

  await createWorkspace(page, workspace);
  const guide = page.getByRole("group", { name: t("guideTitle") });
  await expect(guide).toBeVisible();
  // A new workspace seeds the built-in Chief of Staff ("领航狐"), so Step 2 (agent ready) starts completed.
  await expect(guide.getByText(t("guideProgress", { done: 1, total: 3 }), { exact: true })).toBeVisible();
  await guide.getByRole("button", { name: t("guideExpand"), exact: true }).click();
  await expect(guide.getByRole("button", { name: t("guideStepRuntime"), exact: true }))
    .toHaveAttribute("aria-pressed", "true");
  await expect(guide.getByText(`--workspace ${workspace.slug}`)).toBeVisible();

  await guide.getByRole("button", { name: t("guideDismiss"), exact: true }).click();
  await expect(guide).toHaveCount(0);

  const nav = page.getByRole("navigation", { name: t("workspaceNav") });
  const reopen = nav.getByRole("button", { name: t("guideReopen"), exact: true });
  await expect(reopen).toBeVisible();

  await page.reload();
  await expect(guide).toHaveCount(0);
  await reopen.click();
  await expect(guide).toBeVisible();
  await expect(reopen).toHaveCount(0);
});

test("a wrong code shows the generic error and stays on login", async ({ page }) => {
  await page.goto("/login");
  await verifyEmail(page, account().email, "000000");
  await expect(page.getByRole("main").getByRole("alert")).toHaveText(t("errorInvalidCode"));
  await expect(page.getByLabel(t("verificationCode"), { exact: true }))
    .toHaveAccessibleDescription(t("errorInvalidCode"));
  await expect(page).toHaveURL("/login");
});

test("an unknown workspace slug shows the not-found message", async ({ page }) => {
  await signUp(page, account());
  await page.goto(`/${account().slug}`);
  await expect(page.getByText(t("workspaceNotFound"))).toBeVisible();
});

test("a taken slug shows an error associated with the slug field", async ({ page, browser, baseURL }) => {
  const owner = account();
  await signUp(page, owner);
  const other = await browser.newContext({ baseURL });
  try {
    const signup = await other.newPage();
    await signup.goto("/login");
    await verifyEmail(signup, account().email);
    await signup.getByLabel(t("workspaceName"), { exact: true }).fill("Another workspace");
    const slug = signup.getByLabel(t("slug"), { exact: true });
    await slug.fill(owner.slug);
    await signup.getByRole("button", { name: t("createWorkspace"), exact: true }).click();
    await expect(slug).toHaveAccessibleDescription(t("errorSlugTaken"));
    await expect(signup).toHaveURL("/onboarding");
  } finally {
    await other.close();
  }
});

test("a created API token is listed, shown in full only once, and can be revoked", async ({ page }) => {
  await signUp(page, account());
  await openSettings(page, "tokens");
  await expect(page.getByText(t("tokensEmpty"))).toBeVisible();
  await page.getByRole("button", { name: t("newToken") }).click();
  const name = "Browser smoke token";
  const form = settingsDialog(page).getByRole("dialog");
  await form.getByLabel(t("tokenName")).fill(name);
  await form.getByRole("button", { name: t("createToken"), exact: true }).click();

  const created = page.getByRole("dialog", { name: t("tokenCreated") });
  const plaintext = /bat_[0-9a-f]{40}/;
  await expect(created.getByText(plaintext)).toBeVisible();
  await expect(created.getByText(t("tokenOnce"))).toBeVisible();
  await created.getByRole("button", { name: t("close"), exact: true }).click();
  await expect(created).toHaveCount(0);
  const row = page.getByRole("row").filter({ has: page.getByRole("rowheader", { name, exact: true }) });
  await expect(row).toBeVisible();
  await expect(page.getByText(plaintext)).toHaveCount(0);

  // The dialog is not part of the URL, so a reload returns to the page underneath.
  await page.reload();
  await expect(settingsDialog(page)).toHaveCount(0);
  await openSettings(page, "tokens");
  await expect(row).toBeVisible();
  await expect(page.getByText(plaintext)).toHaveCount(0);
  await row.getByRole("button", { name: t("revokeToken") }).click();
  await page.getByRole("dialog", { name: t("confirmRevoke") })
    .getByRole("button", { name: t("confirmRevoke"), exact: true }).click();
  await expect(row).toHaveCount(0);
  await expect(page.getByText(t("tokensEmpty"))).toBeVisible();
});

for (const path of ["/login", "/cli-auth"]) {
  test(`${path} cannot be framed`, async ({ request }) => {
    const response = await request.get(path);
    expect(response.ok()).toBe(true);
    expect(response.headers()["content-security-policy"]).toBe("frame-ancestors 'none'");
    expect(response.headers()["x-frame-options"]).toBe("DENY");
  });
}

test("narrow screens use a drawer and wide screens a collapsible sidebar that is remembered", async ({ page }) => {
  const workspace = account();
  await signUp(page, workspace);
  const menu = page.getByRole("button", { name: t("openNavMenu"), exact: true });
  const collapse = page.getByRole("button", { name: t("collapseSidebar"), exact: true });
  const expand = page.getByRole("button", { name: t("expandSidebar"), exact: true });

  await page.setViewportSize({ width: 643, height: 800 });
  await expect(menu).toBeVisible();
  await expect(collapse).toBeHidden();
  await menu.click();
  const drawer = page.getByRole("dialog", { name: t("navMenu"), exact: true });
  await drawer.getByRole("link", { name: t("navWorkforce"), exact: true }).click();
  await expect(page).toHaveURL(`/${workspace.slug}/agents`);
  await expect(drawer).toBeHidden();
  await expect(menu).toBeFocused();

  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(menu).toBeHidden();
  await collapse.click();
  await expect(page.getByRole("navigation", { name: t("workspaceNav") }).getByText(t("navWorkforce"), { exact: true })).not.toBeInViewport();
  await page.reload();
  await expect(expand).toBeVisible();
  await expand.click();
  await expect(collapse).toBeVisible();
});
