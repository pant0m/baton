import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { switchIssueLayout, workspace, write } from "./support/work";

type Box = { x: number; y: number; width: number; height: number };

function overlaps(a: Box, b: Box) {
  return a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
}

async function visibleBox(locator: Locator) {
  return await locator.isVisible() ? await locator.boundingBox() : null;
}

async function createIssues(page: Page, workspaceId: string, issues: { title: string; status_key: string }[]) {
  const created: { id: string; identifier: string }[] = [];
  for (const issue of issues) {
    const response = await write(page, "POST", "/api/issues", workspaceId, issue);
    expect(response.status()).toBe(201);
    created.push(await response.json() as { id: string; identifier: string });
  }
  return created;
}

test("moving the board cursor back to the first column scrolls its card clear of the scroll button", async ({ page }) => {
  const owner = await workspace(page);
  await createIssues(page, owner.id, [
    { title: "Backlog card", status_key: "backlog" },
    { title: "Finished card", status_key: "done" },
  ]);
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(`/${owner.slug}/issues`);
  const scroller = page.locator("[data-board-scroller]");
  await expect(page.getByRole("link", { name: "Backlog card", exact: true })).toBeVisible();
  await page.locator("main h1").click();

  await page.keyboard.press("j");
  const focused = page.locator('[data-keyboard-focused="true"]');
  await expect(focused).toContainText("Backlog card");
  await page.keyboard.press("ArrowRight");
  await expect(focused).toContainText("Finished card");
  await expect.poll(() => scroller.evaluate(element => element.scrollLeft)).toBeGreaterThan(0);

  await page.keyboard.press("ArrowLeft");
  await expect(focused).toContainText("Backlog card");
  const leftButton = page.getByRole("button", { name: t("issueBoardScrollLeft"), exact: true });
  await expect.poll(async () => {
    const card = (await focused.boundingBox())!;
    const area = (await scroller.boundingBox())!;
    const button = await visibleBox(leftButton);
    return card.x >= area.x && (!button || card.x >= button.x + button.width);
  }).toBe(true);
});

test("the batch toolbar clears the sidebar, the bottom bar and the quick chat button at every width", async ({ page }) => {
  const owner = await workspace(page);
  const issues = await createIssues(page, owner.id, [
    { title: "Batch one", status_key: "todo" },
    { title: "Batch two", status_key: "todo" },
  ]);
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(`/${owner.slug}/issues`);
  await switchIssueLayout(page, "issueListView");
  for (const issue of issues) {
    await page.getByRole("checkbox", { name: t("batchSelectIssue", { identifier: issue.identifier }), exact: true }).check();
  }
  const toolbar = page.getByRole("toolbar", { name: t("batchToolbarLabel"), exact: true });
  const chrome = [
    page.locator("aside").first(),
    page.getByRole("region", { name: t("shellBarLabel"), exact: true }),
    page.getByRole("button", { name: t("quickChatLauncher"), exact: true }),
  ];

  for (const width of [1280, 768, 390]) {
    await page.setViewportSize({ width, height: 800 });
    await expect(toolbar).toBeVisible();
    const box = (await toolbar.boundingBox())!;
    expect(box.x, `${width}px`).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width, `${width}px`).toBeLessThanOrEqual(width);
    for (const part of chrome) {
      const other = await visibleBox(part);
      if (other) expect(overlaps(box, other), `${width}px: ${part.toString()}`).toBe(false);
    }
  }
});
