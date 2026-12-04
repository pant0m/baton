import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { verifyEmail } from "./support/browser";
import { joinAsMember } from "./support/member";
import { webUrl } from "./support/ports";
import { issueLink, workspace, write } from "./support/work";

const button = (root: Page | Locator, name: string) => root.getByRole("button", { name, exact: true });
const viewMenu = (page: Page, name?: string, state: "viewMenuActive" | "viewMenuModified" = "viewMenuActive") =>
  button(page, name === undefined ? t("viewMenu") : t(state, { name }));
const highPriorityPillLabel = `${t("issueFilterFacetPriority")}: ${t("issuePriorityHigh")}`;
const listView = (page: Page) => button(page, t("issueListView"));

function responseTo(page: Page, method: string, pathname: string | RegExp) {
  return page.waitForResponse(response => {
    const path = new URL(response.url()).pathname;
    return response.request().method() === method && (typeof pathname === "string" ? path === pathname : pathname.test(path));
  });
}

async function openMenu(page: Page, name?: string, state?: "viewMenuActive" | "viewMenuModified") {
  await viewMenu(page, name, state).click();
  return page.getByRole("menu", { name: name === undefined ? t("viewMenu") : t(state ?? "viewMenuActive", { name }), exact: true });
}

async function saveView(page: Page, name: string, saveItem: "viewSave" | "viewSaveAsNew" | "viewSaveAsMine" = "viewSave") {
  const dialog = page.getByRole("dialog", { name: t("viewSaveTitle"), exact: true });
  await page.getByRole("menuitem", { name: t(saveItem), exact: true }).click();
  await dialog.getByLabel(t("viewName"), { exact: true }).fill(name);
  return dialog;
}

async function expectHighPriorityList(page: Page) {
  await expect(page.locator("[data-active-filter-pills]").getByText(highPriorityPillLabel, { exact: true })).toBeVisible();
  await expect(listView(page)).toHaveAttribute("aria-pressed", "true");
  await expect(issueLink(page, "登录页报错")).toBeVisible();
  await expect(issueLink(page, "整理发布说明")).toBeHidden();
}

test("a saved view restores its conditions, is shared by link, and stops opening once unshared", async ({ page, context, browser, baseURL }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const owner = await workspace(page);
  for (const issue of [{ title: "登录页报错", priority: "high" }, { title: "整理发布说明", priority: "low" }]) {
    expect((await write(page, "POST", "/api/issues", owner.id, issue)).status()).toBe(201);
  }
  const created = await write(page, "POST", "/api/projects", owner.id, { name: "发布计划" });
  expect(created.status()).toBe(201);
  const project = await created.json() as { id: string };
  expect((await write(page, "POST", "/api/issues", owner.id, { title: "项目内任务", project_id: project.id })).status()).toBe(201);

  await page.goto(`/${owner.slug}/issues`);
  await expect(issueLink(page, "整理发布说明")).toBeVisible();
  await button(page, t("issueFilterButton")).click();
  const filterMenu = page.getByRole("dialog", { name: t("issueFilterButton") });
  await button(filterMenu, t("issueFilterFacetPriority")).click();
  await button(filterMenu, t("issuePriorityHigh")).click();
  await page.keyboard.press("Escape");
  await listView(page).click();
  await expect(issueLink(page, "整理发布说明")).toBeHidden();

  // Save, with the name conflict shown on the field.
  await openMenu(page);
  let dialog = await saveView(page, "高优任务");
  let saved = responseTo(page, "POST", "/api/issue-views");
  await button(dialog, t("save")).click();
  expect((await saved).status()).toBe(201);
  await expect(dialog).toBeHidden();
  await expect(viewMenu(page, "高优任务")).toBeVisible();
  await openMenu(page, "高优任务");
  dialog = await saveView(page, "高优任务", "viewSaveAsNew");
  const conflict = responseTo(page, "POST", "/api/issue-views");
  await button(dialog, t("save")).click();
  expect((await conflict).status()).toBe(409);
  await expect(dialog.getByText(t("viewNameTaken"), { exact: true })).toBeVisible();
  await button(dialog, t("cancel")).click();

  // A reload keeps the view; editing a filter marks it as modified without changing what is stored.
  await page.reload();
  await expect(viewMenu(page, "高优任务")).toBeVisible();
  await expectHighPriorityList(page);
  await button(page, t("issueFilterPillRemove", { label: highPriorityPillLabel })).click();
  await expect(viewMenu(page, "高优任务", "viewMenuModified")).toBeVisible();
  await expect(issueLink(page, "整理发布说明")).toBeVisible();
  await (await openMenu(page, "高优任务", "viewMenuModified")).getByRole("menuitemradio", { name: "高优任务", exact: true }).click();
  await expect(viewMenu(page, "高优任务")).toBeVisible();
  await expectHighPriorityList(page);

  // Share it and copy the link.
  let menu = await openMenu(page, "高优任务");
  const shared = responseTo(page, "PATCH", /^\/api\/issue-views\/[\w-]+$/u);
  await menu.getByRole("menuitemcheckbox", { name: t("viewShare"), exact: true }).click();
  expect((await shared).status()).toBe(200);
  await expect(menu.getByRole("menuitemcheckbox", { name: t("viewShare"), exact: true })).toBeChecked();
  await menu.getByRole("menuitem", { name: t("viewCopyLink"), exact: true }).click();
  await expect(page.getByText(t("viewLinkCopied", { name: "高优任务" }), { exact: true })).toBeVisible();
  const link = await page.evaluate(() => navigator.clipboard.readText());
  expect(link).toMatch(new RegExp(`^${webUrl}/${owner.slug}/issues\\?view=[\\w-]+$`, "u"));

  // The owner signs in from another browser and gets the same conditions back by name.
  const elsewhere = await browser.newContext({ baseURL });
  try {
    const second = await elsewhere.newPage();
    await second.goto(`/${owner.slug}/issues`);
    await verifyEmail(second, owner.email);
    await expect(second).toHaveURL(`/${owner.slug}/issues`);
    await expect(issueLink(second, "整理发布说明")).toBeVisible();
    await (await openMenu(second)).getByRole("menuitemradio", { name: "高优任务", exact: true }).click();
    await expect(viewMenu(second, "高优任务")).toBeVisible();
    await expectHighPriorityList(second);
  } finally {
    await elsewhere.close();
  }

  const memberContext = await browser.newContext({ baseURL });
  try {
    const member = await memberContext.newPage();
    await joinAsMember(member, owner);
    // The member's results come from the normal issue list under their own membership.
    const listed = responseTo(member, "GET", "/api/issues");
    await member.goto(link);
    expect((await listed).request().headers()["x-workspace-id"]).toBe(owner.id);
    await expect(viewMenu(member, "高优任务")).toBeVisible();
    await expect(member).toHaveURL(`/${owner.slug}/issues`);
    await expectHighPriorityList(member);
    menu = await openMenu(member, "高优任务");
    await expect(menu.getByText(t("viewShared"), { exact: true })).toBeVisible();
    await expect(menu.getByRole("menuitem", { name: t("viewUpdate"), exact: true })).toBeHidden();
    await expect(menu.getByRole("menuitem", { name: t("viewDelete"), exact: true })).toBeHidden();
    await expect(menu.getByRole("menuitem", { name: t("viewSaveAsMine"), exact: true })).toBeVisible();
    await member.keyboard.press("Escape");

    // Unsharing makes the same link unavailable for the member.
    menu = await openMenu(page, "高优任务");
    const unshared = responseTo(page, "PATCH", /^\/api\/issue-views\/[\w-]+$/u);
    await menu.getByRole("menuitemcheckbox", { name: t("viewShare"), exact: true }).click();
    expect((await unshared).status()).toBe(200);
    await page.keyboard.press("Escape");
    const refused = responseTo(member, "GET", /^\/api\/issue-views\/[\w-]+$/u);
    await member.goto(link);
    expect((await refused).status()).toBe(404);
    await expect(member.getByText(t("viewUnavailable"), { exact: true })).toBeVisible();
    await expect(viewMenu(member)).toBeVisible();
    await expect(member).toHaveURL(`/${owner.slug}/issues`);
  } finally {
    await memberContext.close();
  }

  // A view saved on a project page stays on that page.
  await page.goto(`/${owner.slug}/projects/${project.id}`);
  await expect(issueLink(page, "项目内任务")).toBeVisible();
  menu = await openMenu(page);
  await expect(menu.getByRole("menuitemradio", { name: "高优任务", exact: true })).toBeHidden();
  dialog = await saveView(page, "项目视图");
  saved = responseTo(page, "POST", "/api/issue-views");
  await button(dialog, t("save")).click();
  expect((await saved).status()).toBe(201);
  await expect(viewMenu(page, "项目视图")).toBeVisible();
  await (await openMenu(page, "项目视图")).getByRole("menuitem", { name: t("viewCopyLink"), exact: true }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText()))
    .toMatch(new RegExp(`^${webUrl}/${owner.slug}/projects/${project.id}\\?view=[\\w-]+$`, "u"));

  await page.goto(`/${owner.slug}/issues`);
  await expect(viewMenu(page, "高优任务")).toBeVisible();
  menu = await openMenu(page, "高优任务");
  await expect(menu.getByRole("menuitemradio", { name: "高优任务", exact: true })).toBeVisible();
  await expect(menu.getByRole("menuitemradio", { name: "项目视图", exact: true })).toBeHidden();
});
