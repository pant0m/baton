import { expect, type Locator, type Page } from "@playwright/test";
import { t, type MessageKey } from "../../packages/views/i18n";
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

export async function write(page: Page, method: "POST" | "PATCH" | "PUT" | "DELETE", path: string, workspaceId: string, data?: object) {
  const csrf = (await page.context().cookies(page.url())).find(cookie => cookie.name === "baton_csrf");
  if (!csrf) throw new Error("Missing CSRF cookie");
  return page.request.fetch(path, { method, data, headers: { "X-Workspace-ID": workspaceId, "X-CSRF-Token": csrf.value } });
}

export async function uploadAttachment(page: Page, workspaceId: string, file: { name: string; mimeType: string; buffer: Buffer }) {
  const csrf = (await page.context().cookies(page.url())).find(cookie => cookie.name === "baton_csrf");
  if (!csrf) throw new Error("Missing CSRF cookie");
  const response = await page.request.post("/api/attachments", {
    multipart: { file }, headers: { "X-Workspace-ID": workspaceId, "X-CSRF-Token": csrf.value },
  });
  expect(response.status()).toBe(201);
  return await response.json() as { id: string; filename: string };
}

export async function pickComposerChipById(dialog: Locator, property: MessageKey, optionId: string) {
  const name = t(property);
  await dialog.getByRole("button", { name, exact: true }).click();
  const menu = dialog.getByRole("menu", { name, exact: true });
  await menu.locator(`[data-menu-item-id="${optionId}"]`).click();
}

export async function createIssue(page: Page, title: string,
  options: { status?: string; assignee?: string; project?: string; labels?: readonly string[] } = {}) {
  await page.getByRole("button", { name: t("issueNew"), exact: true }).click();
  const dialog = page.getByRole("dialog", { name: t("issueNew") });
  await dialog.getByLabel(t("issueTitle"), { exact: true }).fill(title);
  if (options.project) await pickComposerChipById(dialog, "projects", options.project);
  if (options.assignee) await pickComposerChipById(dialog, "issueAssignee", options.assignee);
  if (options.status) await pickComposerChipById(dialog, "issueStatus", options.status);
  if (options.labels?.length) {
    await dialog.getByRole("button", { name: t("labels"), exact: true }).click();
    const menu = dialog.getByRole("menu", { name: t("labels"), exact: true });
    for (const name of options.labels) {
      const toggle = menu.getByRole("menuitemcheckbox", { name, exact: true });
      await toggle.click();
      await expect(toggle).toHaveAttribute("aria-checked", "true");
    }
    await page.keyboard.press("Escape");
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

export async function chooseIssueProperty(root: Page | Locator, property: MessageKey, option: string | RegExp) {
  const name = t(property);
  const trigger = root.getByRole("button", { name, exact: true });
  const add = root.getByRole("button", { name: t("issueAddProperty"), exact: true });
  await expect(trigger.or(add).first()).toBeVisible();
  if (!(await trigger.isVisible())) {
    await add.click();
    await root.getByRole("menuitem", { name, exact: true }).click();
  }
  if (await trigger.getAttribute("aria-expanded") !== "true") await trigger.click();
  const menu = root.getByRole("menu", { name, exact: true });
  await menu.getByRole(property === "labels" ? "menuitemcheckbox" : "menuitemradio", { name: option, exact: true }).click();
}

export function issueLink(root: Page | Locator, title: string) {
  return root.getByRole("link", { name: title, exact: true });
}

export function column(page: Page, name: string) {
  return page.getByRole("region", { name, exact: true });
}

export type IssueLayoutKey =
  | "issueBoardView"
  | "issueListView"
  | "issueTableView"
  | "issueSwimlaneView"
  | "issueGanttView";

export async function switchIssueLayout(page: Page, layout: IssueLayoutKey) {
  await page.getByRole("button", { name: t("issueDisplayButton"), exact: true }).click();
  const display = page.getByRole("dialog", { name: t("issueDisplayButton") });
  await display.getByRole("button", { name: t(layout), exact: true }).click();
  await page.keyboard.press("Escape");
}

export async function expectIssueLayout(page: Page, layout: IssueLayoutKey) {
  await page.getByRole("button", { name: t("issueDisplayButton"), exact: true }).click();
  const display = page.getByRole("dialog", { name: t("issueDisplayButton") });
  await expect(display.getByRole("button", { name: t(layout), exact: true })).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("Escape");
}

export function moveButton(page: Page, identifier: string) {
  return page.getByRole("button", { name: t("issueContextMenu", { name: identifier }), exact: true });
}

export async function startDrag(page: Page, identifier: string, target: Locator, verticalFraction: number, offset = 0) {
  const handle = page.getByRole("button", { name: t("issueDrag", { name: identifier }), exact: true });
  await handle.scrollIntoViewIfNeeded();
  const from = await handle.boundingBox();
  const to = await target.boundingBox();
  if (!from || !to) throw new Error("Drag endpoints are missing");
  const x = from.x + from.width / 2;
  const y = from.y + from.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x, y + 8);
  await page.mouse.move(to.x + to.width / 2, to.y + to.height * verticalFraction + offset, { steps: 10 });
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
