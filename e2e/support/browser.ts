import { randomBytes } from "node:crypto";
import { expect, type Page } from "@playwright/test";
import { t } from "../../packages/views/i18n";

export function account() {
  const suffix = randomBytes(6).toString("hex");
  return { email: `e2e-${suffix}@example.test`, slug: `acme-inc-${suffix}`, name: "Acme Inc" };
}

const devCode = "888888";

export async function verifyEmail(page: Page, email: string, code = devCode) {
  await page.getByLabel(t("email"), { exact: true }).fill(email);
  await page.getByRole("button", { name: t("sendCode"), exact: true }).click();
  await expect(page.getByText(t("devCode", { code: devCode }), { exact: true })).toBeVisible();
  await page.getByLabel(t("verificationCode"), { exact: true }).fill(code);
  await page.getByRole("button", { name: t("verifyCode"), exact: true }).click();
}

// Starter issues are off by default so every other suite starts numbering at <PREFIX>-1.
export async function createWorkspace(page: Page, workspace: ReturnType<typeof account>, { starterIssues = false } = {}) {
  await expect(page).toHaveURL("/onboarding");
  await page.getByLabel(t("workspaceName"), { exact: true }).fill(workspace.name);
  await expect(page.getByLabel(t("slug"), { exact: true })).toHaveValue("acme-inc");
  await expect(page.getByLabel(t("issuePrefix"), { exact: true })).toHaveValue("ACM");
  await page.getByLabel(t("slug"), { exact: true }).fill(workspace.slug);
  await page.getByLabel(t("starterIssues"), { exact: true }).setChecked(starterIssues);
  await page.getByRole("button", { name: t("createWorkspace"), exact: true }).click();
  await expect(page).toHaveURL(`/${workspace.slug}/issues`);
  await expect(page.getByRole("complementary").getByText(workspace.name, { exact: true })).toBeVisible();
}

export async function signUp(page: Page, workspace: ReturnType<typeof account>) {
  await page.goto("/login");
  await verifyEmail(page, workspace.email);
  await createWorkspace(page, workspace);
}

/** Signs out through the account menu at the bottom of the sidebar (interface language: Chinese). */
export async function signOut(page: Page) {
  await page.getByRole("button", { name: /的账号菜单$/ }).click();
  await page.getByRole("menuitem", { name: t("logout"), exact: true }).click();
}
