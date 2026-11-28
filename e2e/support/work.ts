import { expect, type Locator, type Page } from "@playwright/test";
import { format, t } from "../../packages/views/i18n";
import { account, signUp } from "./browser";

export async function workspace(page: Page) {
  const owner = account();
  await signUp(page, owner);
  const identity = await page.request.get("/api/me");
  expect(identity.status()).toBe(200);
  const { workspaces } = await identity.json() as { workspaces: { id: string; slug: string }[] };
  const id = workspaces.find(item => item.slug === owner.slug)?.id;
  if (!id) throw new Error("The new workspace is missing from /api/me");
  return { ...owner, id };
}

export async function write(page: Page, method: "POST" | "PATCH" | "PUT", path: string, workspaceId: string, data: object) {
  const csrf = (await page.context().cookies(page.url())).find(cookie => cookie.name === "baton_csrf");
  if (!csrf) throw new Error("Missing CSRF cookie");
  return page.request.fetch(path, { method, data, headers: { "X-Workspace-ID": workspaceId, "X-CSRF-Token": csrf.value } });
}

export async function createIssue(page: Page, title: string,
  options: { status?: string; assignee?: string; project?: string; labels?: readonly string[] } = {}) {
  await page.getByRole("button", { name: t("issueNew"), exact: true }).click();
  const dialog = page.getByRole("dialog", { name: t("issueNew") });
  await dialog.getByLabel(t("issueTitle"), { exact: true }).fill(title);
  if (options.project) await dialog.getByLabel(t("projects"), { exact: true }).selectOption(options.project);
  if (options.assignee) await dialog.getByLabel(t("issueAssignee"), { exact: true }).selectOption(options.assignee);
  if (options.status) await dialog.getByLabel(t("issueStatus"), { exact: true }).selectOption(options.status);
  for (const name of options.labels ?? []) {
    const toggle = dialog.getByRole("group", { name: t("labelPicker"), exact: true }).getByRole("button", { name, exact: true });
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-pressed", "true");
  }
  const created = page.waitForResponse(response => new URL(response.url()).pathname === "/api/issues" &&
    response.request().method() === "POST");
  await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
  const response = await created;
  expect(response.status()).toBe(201);
  await expect(dialog).toBeHidden();
  await expect(issueLink(page, title)).toBeVisible();
  return await response.json() as { id: string; identifier: string; labels: { name: string }[] };
}

export function issueLink(root: Page | Locator, title: string) {
  return root.getByRole("link", { name: title, exact: true });
}

export function column(page: Page, name: string) {
  return page.getByRole("region", { name, exact: true });
}

export function moveButton(page: Page, identifier: string) {
  return page.getByRole("button", { name: format(t("issueMove"), { name: identifier }), exact: true });
}

export async function comment(page: Page, body: string) {
  await page.getByRole("textbox", { name: t("issueCommentBody"), exact: true }).fill(body);
  await page.getByRole("button", { name: t("issueSend"), exact: true }).click();
  await expect(page.getByText(body, { exact: true })).toBeVisible();
}

export function description(page: Page) {
  return page.getByRole("region", { name: t("issueDescription"), exact: true });
}

export async function editDescription(page: Page, body: string) {
  const section = description(page);
  await section.getByRole("button", { name: t("issueEditDescription") }).click();
  await section.getByRole("textbox", { name: t("issueDescription"), exact: true }).fill(body);
  return section;
}
