import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { webUrl } from "./support/ports";
import { observeRealtime } from "./support/realtime";
import { settingsContent } from "./support/settings";
import { switchIssueLayout, workspace, write } from "./support/work";

function responseTo(page: Page, method: string, pathname: string | RegExp) {
  return page.waitForResponse(response => {
    const path = new URL(response.url()).pathname;
    return response.request().method() === method && (typeof pathname === "string" ? path === pathname : pathname.test(path));
  });
}

const properties = (page: Page) => page.getByRole("group", { name: t("issueCustomProperties"), exact: true });

async function createProperty(page: Page, settings: Locator, name: string, kind: string, options?: string) {
  await settings.getByRole("button", { name: t("issuePropertyNew"), exact: true }).first().click();
  const dialog = page.getByRole("dialog", { name: t("issuePropertyNew"), exact: true });
  await dialog.getByLabel(t("issuePropertyName"), { exact: true }).fill(name);
  await dialog.getByLabel(t("issuePropertyKind"), { exact: true }).selectOption(kind);
  if (options) await dialog.getByLabel(t("issuePropertyOptions"), { exact: true }).fill(options);
  const created = responseTo(page, "POST", "/api/issue-properties");
  await dialog.getByRole("button", { name: t("save"), exact: true }).click();
  const response = await created;
  expect(response.status()).toBe(201);
  await expect(dialog).toBeHidden();
  return (await response.json() as { id: string }).id;
}

test("owners define typed issue properties that members edit inline, see live and show as table columns", async ({ page, browser, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await page.goto(`/${owner.slug}/settings/issue-properties`);
  const settings = settingsContent(page, "issuePropertiesNav");
  await expect(settings.getByRole("heading", { name: t("issuePropertiesNav"), level: 1 })).toBeVisible();
  await expect(settings.getByText(t("issuePropertiesEmpty"), { exact: true })).toBeVisible();
  const severity = await createProperty(page, settings, "严重程度", "select", "低\n中\n高");
  const estimate = await createProperty(page, settings, "估时", "number");
  await expect(settings.getByText(t("issuePropertyOptionCount", { count: 3 }), { exact: true })).toBeVisible();

  const created = await write(page, "POST", "/api/issues", owner.id, { title: "带属性的任务" });
  expect(created.status()).toBe(201);
  const issue = await created.json() as { id: string; identifier: string; property_values: Record<string, unknown> };
  expect(issue.property_values).toEqual({});

  const alias = new URL(webUrl);
  alias.hostname = "localhost";
  const memberContext = await browser.newContext({ baseURL: alias.origin });
  try {
    const reader = await memberContext.newPage();
    const socket = await observeRealtime(reader);
    await joinAsMember(reader, owner);
    await socket.connected();
    await reader.goto(`/${owner.slug}/issues/${issue.identifier}`);
    const readerSeverity = properties(reader).getByRole("button", { name: "严重程度", exact: true });
    await expect(readerSeverity).toHaveAttribute("aria-description", t("issuePropertyUnset"));

    await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
    const ownerSeverity = properties(page).getByRole("button", { name: "严重程度", exact: true });
    await ownerSeverity.click();
    const chosen = responseTo(page, "PUT", `/api/issues/${issue.id}/properties/${severity}`);
    await page.getByRole("menu", { name: "严重程度", exact: true }).getByRole("menuitemradio", { name: "高", exact: true }).click();
    expect((await chosen).status()).toBe(200);
    await expect(ownerSeverity).toHaveAttribute("aria-description", "高");
    await expect(readerSeverity).toHaveAttribute("aria-description", "高");

    // The member writes another property of the same issue; the owner's value stays.
    const readerEstimate = properties(reader).getByLabel("估时", { exact: true });
    await readerEstimate.fill("3.5");
    const estimated = responseTo(reader, "PUT", `/api/issues/${issue.id}/properties/${estimate}`);
    await readerEstimate.press("Enter");
    expect((await estimated).status()).toBe(200);
    await expect(properties(page).getByLabel("估时", { exact: true })).toHaveValue("3.5");
    await expect(ownerSeverity).toHaveAttribute("aria-description", "高");
  } finally {
    await memberContext.close();
  }

  // Agents write through the same endpoint; a wrong option names the allowed ones.
  const rejected = await write(page, "PUT", `/api/issues/${issue.id}/properties/${severity}`, owner.id, { value: "紧急" });
  expect(rejected.status()).toBe(400);
  const { error } = await rejected.json() as { error: { code: string; field: string; message: string } };
  expect(error).toMatchObject({ code: "validation", field: "value" });
  expect(error.message).toContain(`"低", "中", "高"`);

  await page.goto(`/${owner.slug}/issues`);
  await switchIssueLayout(page, "issueTableView");
  await page.getByRole("button", { name: t("issueDisplayButton"), exact: true }).click();
  const display = page.getByRole("dialog", { name: t("issueDisplayButton") });
  const columns = display.getByRole("group", { name: t("issueDisplayPropertyColumns"), exact: true });
  const toggle = columns.getByRole("button", { name: "严重程度", exact: true });
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("Escape");
  const table = page.getByRole("table");
  await expect(table.getByRole("columnheader", { name: "严重程度", exact: true })).toBeVisible();
  await expect(table.getByRole("row").filter({ hasText: "带属性的任务" })).toContainText("高");
  await page.reload();
  await expect(page.getByRole("table").getByRole("columnheader", { name: "严重程度", exact: true })).toBeVisible();

  // Archiving keeps the value readable on the issue; it can still be cleared there.
  await page.goto(`/${owner.slug}/settings/issue-properties`);
  await settings.getByRole("button", { name: t("issuePropertyArchiveNamed", { name: "严重程度" }), exact: true }).click();
  const confirm = page.getByRole("dialog", { name: t("issuePropertyArchive"), exact: true });
  const archived = responseTo(page, "POST", `/api/issue-properties/${severity}/archive`);
  await confirm.getByRole("button", { name: t("issuePropertyArchiveAction"), exact: true }).click();
  expect((await archived).status()).toBe(200);
  await expect(settings.getByRole("list", { name: t("issuePropertiesArchived"), exact: true })).toContainText("严重程度");

  await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
  const archivedName = t("issuePropertyArchivedName", { name: "严重程度" });
  await expect(properties(page).getByText(archivedName, { exact: true })).toBeVisible();
  await expect(properties(page)).toContainText("高");
  const cleared = responseTo(page, "PUT", `/api/issues/${issue.id}/properties/${severity}`);
  await properties(page).getByRole("button", { name: t("issuePropertyClearNamed", { name: archivedName }), exact: true }).click();
  expect((await cleared).status()).toBe(200);
  await expect(properties(page).getByText(archivedName, { exact: true })).toHaveCount(0);
});

test("only owners and admins manage properties; members read them", async ({ page, browser }) => {
  const owner = await workspace(page);
  const created = await write(page, "POST", "/api/issue-properties", owner.id, { name: "团队", kind: "text" });
  expect(created.status()).toBe(201);

  const memberContext = await browser.newContext();
  try {
    const reader = await memberContext.newPage();
    await joinAsMember(reader, owner);
    await reader.goto(`/${owner.slug}/settings/issue-properties`);
    const settings = settingsContent(reader, "issuePropertiesNav");
    await expect(settings.getByText(t("issuePropertiesReadOnly"), { exact: true })).toBeVisible();
    await expect(settings.getByText("团队", { exact: true })).toBeVisible();
    await expect(settings.getByRole("button", { name: t("issuePropertyNew"), exact: true })).toHaveCount(0);
    const refused = await write(reader, "POST", "/api/issue-properties", owner.id, { name: "另一个", kind: "text" });
    expect(refused.status()).toBe(403);
  } finally {
    await memberContext.close();
  }
});
