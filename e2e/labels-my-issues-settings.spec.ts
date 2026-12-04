import { expect, test, type Locator, type Page } from "@playwright/test";
import { t, type MessageKey } from "../packages/views/i18n";
import { webUrl } from "./support/ports";
import { chooseIssueProperty, column, createIssue, issueLink, workspace, write } from "./support/work";

const button = (root: Page | Locator, name: string) => root.getByRole("button", { name, exact: true });
const sidebar = (page: Page) => page.getByRole("navigation", { name: t("workspaceNav"), exact: true });
const shell = (page: Page) => page.getByRole("complementary");
const card = (root: Page | Locator, id: string) => root.locator(`li[data-issue-id="${id}"]`);
const labelList = (page: Page) => page.getByRole("list", { name: t("labels"), exact: true });
const labelRow = (page: Page, name: string) => labelList(page).getByRole("listitem").filter({ hasText: name });

function responseTo(page: Page, method: string, pathname: string | RegExp) {
  return page.waitForResponse(response => {
    const path = new URL(response.url()).pathname;
    return response.request().method() === method && (typeof pathname === "string" ? path === pathname : pathname.test(path));
  });
}

async function createLabel(page: Page, name: string, swatch: { hex: string } | { name: string; color: string }) {
  // The empty state repeats the header action, so either one opens the same dialog.
  await button(page, t("labelNew")).first().click();
  const dialog = page.getByRole("dialog", { name: t("labelNew"), exact: true });
  await dialog.getByLabel(t("labelName"), { exact: true }).fill(name);
  const hex = dialog.getByLabel(t("labelColorHex"), { exact: true });
  if ("hex" in swatch) await hex.fill(swatch.hex);
  else {
    // Swatches are visually hidden radios inside their painted labels, so pick one from the keyboard.
    const radio = dialog.getByRole("radio", { name: swatch.name, exact: true });
    await radio.press("Space");
    await expect(radio).toBeChecked();
    await expect(hex).toHaveValue(swatch.color);
  }
  const created = responseTo(page, "POST", "/api/labels");
  await button(dialog, t("save")).click();
  expect((await created).status()).toBe(201);
  await expect(dialog).toBeHidden();
  await expect(labelRow(page, name)).toContainText("hex" in swatch ? swatch.hex : swatch.color);
}

test("colorful labels flow from settings onto board, list, filters and the issue sidebar, and deletion detaches them", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await page.goto(`/${owner.slug}/settings/labels`);
  await expect(page.getByRole("heading", { name: t("labels"), level: 1 })).toBeVisible();
  await expect(page.getByText(t("labelsEmpty"), { exact: true })).toBeVisible();
  await createLabel(page, "高优缺陷", { hex: "#ef4444" });
  await createLabel(page, "界面打磨", { name: t("labelSwatchBlue"), color: "#3b82f6" });

  await button(page, t("labelEditNamed", { name: "界面打磨" })).click();
  const edit = page.getByRole("dialog", { name: t("labelEdit"), exact: true });
  const name = edit.getByLabel(t("labelName"), { exact: true });
  await expect(name).toHaveValue("界面打磨");
  await name.fill("高优缺陷");
  const conflict = responseTo(page, "PATCH", /^\/api\/labels\/[\w-]+$/u);
  await button(edit, t("save")).click();
  expect((await conflict).status()).toBe(409);
  await expect(edit.getByText(t("errorLabelNameTaken"), { exact: true })).toBeVisible();
  await name.fill("界面优化");
  const renamed = responseTo(page, "PATCH", /^\/api\/labels\/[\w-]+$/u);
  await button(edit, t("save")).click();
  expect((await renamed).status()).toBe(200);
  await expect(edit).toBeHidden();
  await expect(labelList(page).getByRole("listitem")).toHaveCount(2);
  await expect(labelRow(page, "界面优化")).toContainText("#3b82f6");
  await expect(labelList(page).getByText("界面打磨")).toHaveCount(0);

  await page.goto(`/${owner.slug}/issues`);
  const labeledTitle = "修复登录页白屏";
  const plainTitle = "整理发布说明";
  const labeled = await createIssue(page, labeledTitle, { labels: ["高优缺陷"] });
  expect(labeled.labels.map(label => label.name)).toEqual(["高优缺陷"]);
  const plain = await createIssue(page, plainTitle);

  const todo = column(page, t("statusTodo"));
  await expect(card(todo, labeled.id).getByText("高优缺陷", { exact: true })).toBeVisible();
  await expect(card(todo, plain.id).locator("[data-label-chip]")).toHaveCount(0);
  await button(page, t("issueListView")).click();
  await expect(button(page, t("issueListView"))).toHaveAttribute("aria-pressed", "true");
  await expect(card(page, labeled.id).getByText("高优缺陷", { exact: true })).toBeVisible();
  await expect(card(page, plain.id).locator("[data-label-chip]")).toHaveCount(0);

  await button(page, t("issueFilterButton")).click();
  const filterMenu = page.getByRole("dialog", { name: t("issueFilterButton") });
  await button(filterMenu, t("issueFilterFacetLabel")).click();
  await button(filterMenu, "高优缺陷").click();
  await page.keyboard.press("Escape");
  await expect(page.locator("[data-active-filter-pills]").getByText(`${t("issueFilterFacetLabel")}: 高优缺陷`, { exact: true })).toBeVisible();
  await expect(issueLink(page, labeledTitle)).toBeVisible();
  await expect(issueLink(page, plainTitle)).toBeHidden();
  await button(page, t("issueClearFilters")).click();
  await expect(page.locator("[data-active-filter-pills]")).toHaveCount(0);
  await expect(issueLink(page, labeledTitle)).toBeVisible();
  await expect(issueLink(page, plainTitle)).toBeVisible();

  await issueLink(page, labeledTitle).click();
  await expect(page).toHaveURL(`/${owner.slug}/issues/${labeled.identifier}`);
  const labels = button(page, t("labels"));
  await labels.click();
  const choices = page.getByRole("menu", { name: t("labels"), exact: true });
  const bug = choices.getByRole("menuitemcheckbox", { name: "高优缺陷", exact: true });
  const ui = choices.getByRole("menuitemcheckbox", { name: "界面优化", exact: true });
  await expect(bug).toHaveAttribute("aria-checked", "true");
  await expect(ui).toHaveAttribute("aria-checked", "false");
  const attached = responseTo(page, "PATCH", `/api/issues/${labeled.id}`);
  await chooseIssueProperty(page, "labels", "界面优化");
  expect((await attached).status()).toBe(200);
  await expect(ui).toHaveAttribute("aria-checked", "true");
  await page.reload();
  await labels.click();
  await expect(bug).toHaveAttribute("aria-checked", "true");
  await expect(ui).toHaveAttribute("aria-checked", "true");

  await page.goto(`/${owner.slug}/settings/labels`);
  await button(page, t("labelDeleteNamed", { name: "界面优化" })).click();
  const confirm = page.getByRole("dialog", { name: t("labelDelete"), exact: true });
  await expect(confirm.getByText(t("labelDeleteWarning"), { exact: true })).toBeVisible();
  const deleted = responseTo(page, "DELETE", /^\/api\/labels\/[\w-]+$/u);
  await button(confirm, t("labelDelete")).click();
  expect((await deleted).ok()).toBe(true);
  await expect(confirm).toBeHidden();
  await expect(labelList(page).getByRole("listitem")).toHaveCount(1);
  await expect(labelRow(page, "高优缺陷")).toBeVisible();

  await page.goto(`/${owner.slug}/issues/${labeled.identifier}`);
  await labels.click();
  await expect(bug).toHaveAttribute("aria-checked", "true");
  await expect(ui).toHaveCount(0);
  await expect(page.getByText("界面优化", { exact: true })).toHaveCount(0);
});

test("My Issues groups the current user's work, and general and profile settings rename the workspace and the user", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const { user } = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };
  expect((await write(page, "POST", "/api/labels", owner.id, { name: "前端", color: "#10b981" })).status()).toBe(201);
  await page.reload();

  const activeTitle = "实现看板拖拽动画";
  const queuedTitle = "补充接口文档";
  const unassignedTitle = "调研导出格式";
  await createIssue(page, activeTitle, { status: "in_progress", assignee: `member:${user.id}`, labels: ["前端"] });
  await createIssue(page, queuedTitle, { status: "todo", assignee: `member:${user.id}` });
  await createIssue(page, unassignedTitle, { status: "todo", assignee: "none" });

  const tasksNav = page.getByRole("navigation", { name: t("tasksNav"), exact: true });
  await tasksNav.getByRole("link", { name: t("myIssues"), exact: true }).click();
  await expect(page).toHaveURL(`/${owner.slug}/my-issues`);
  await expect(page.getByRole("heading", { name: t("myIssues"), level: 1 })).toBeVisible();
  await expect(tasksNav.getByRole("link", { name: t("myIssues"), exact: true })).toHaveAttribute("aria-current", "page");
  await expect(sidebar(page).getByRole("link", { name: t("issues"), exact: true })).toHaveAttribute("aria-current", "page");
  const tabs = page.getByRole("group", { name: t("myIssuesTabs"), exact: true });
  const list = (tab: MessageKey) => page.getByRole("list", { name: t("myIssuesList", { tab: t(tab) }), exact: true });
  const row = (root: Locator, title: string) => root.getByRole("listitem").filter({ has: issueLink(page, title) });

  await expect(button(tabs, t("myIssuesAssigned"))).toHaveAttribute("aria-pressed", "true");
  const assigned = list("myIssuesAssigned");
  await expect(assigned.getByRole("listitem")).toHaveCount(2);
  await expect(row(assigned, activeTitle).getByText("前端", { exact: true })).toBeVisible();
  await expect(row(assigned, activeTitle).getByText(t("statusInProgress"), { exact: true })).toBeVisible();
  await expect(issueLink(assigned, queuedTitle)).toBeVisible();
  await expect(issueLink(page, unassignedTitle)).toBeHidden();

  await button(tabs, t("myIssuesInProgress")).click();
  await expect(button(tabs, t("myIssuesInProgress"))).toHaveAttribute("aria-pressed", "true");
  const inProgress = list("myIssuesInProgress");
  await expect(inProgress.getByRole("listitem")).toHaveCount(1);
  await expect(issueLink(inProgress, activeTitle)).toBeVisible();

  await button(tabs, t("myIssuesCreated")).click();
  const created = list("myIssuesCreated");
  await expect(created.getByRole("listitem")).toHaveCount(3);
  for (const title of [activeTitle, queuedTitle, unassignedTitle]) await expect(issueLink(created, title)).toBeVisible();

  await page.goto(`/${owner.slug}/settings/general`);
  await expect(page.getByRole("heading", { name: t("settingsGeneral"), level: 1 })).toBeVisible();
  const workspaceName = page.getByLabel(t("workspaceName"), { exact: true });
  await expect(workspaceName).toHaveValue(owner.name);
  await expect(page.getByText(`/${owner.slug}`, { exact: true })).toBeVisible();
  const renamedWorkspace = "星河研发中心";
  await workspaceName.fill(renamedWorkspace);
  const workspaceSaved = responseTo(page, "PATCH", "/api/workspace");
  await button(page, t("save")).click();
  expect((await workspaceSaved).status()).toBe(200);
  await expect(page.getByRole("status").filter({ hasText: t("saved") })).toBeVisible();
  await expect(shell(page).getByText(renamedWorkspace, { exact: true })).toBeVisible();
  await page.reload();
  await expect(workspaceName).toHaveValue(renamedWorkspace);
  await expect(shell(page).getByText(renamedWorkspace, { exact: true })).toBeVisible();

  await page.getByRole("navigation", { name: t("settingsNav"), exact: true })
    .getByRole("link", { name: t("settingsProfile"), exact: true }).click();
  await expect(page).toHaveURL(`/${owner.slug}/settings/profile`);
  await expect(page.getByRole("heading", { name: t("settingsProfile"), level: 1 })).toBeVisible();
  const displayName = page.getByLabel(t("profileDisplayName"), { exact: true });
  await expect(displayName).toHaveValue(user.name);
  await expect(page.getByLabel(t("profileEmail"), { exact: true })).toHaveValue(owner.email);
  await expect(page.getByRole("list", { name: t("profileWorkspaces"), exact: true }).getByText(renamedWorkspace, { exact: true })).toBeVisible();
  const renamedUser = "林知远";
  await displayName.fill(renamedUser);
  const profileSaved = responseTo(page, "PATCH", "/api/me");
  await button(page, t("save")).click();
  expect((await profileSaved).status()).toBe(200);
  await expect(page.getByRole("status").filter({ hasText: t("saved") })).toBeVisible();
  await expect(shell(page).getByText(renamedUser, { exact: true })).toBeVisible();
  await page.reload();
  await expect(displayName).toHaveValue(renamedUser);
  await expect(shell(page).getByText(renamedUser, { exact: true })).toBeVisible();
});
