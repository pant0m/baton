import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { workspace, write } from "./support/work";

async function rowHeights(list: Locator) {
  // The divider between rows is a border, so compare the height inside it.
  return list.getByRole("listitem").evaluateAll(rows => rows.map(row => row.clientHeight));
}

async function looksLikeAButton(control: Locator) {
  return control.evaluate(node => {
    const style = getComputedStyle(node);
    return style.borderTopWidth !== "0px" && style.borderTopStyle !== "none";
  });
}

async function inViewport(page: Page, target: Locator) {
  const box = await target.boundingBox();
  const viewport = page.viewportSize();
  return Boolean(box && viewport && box.y >= 0 && box.y + box.height <= viewport.height);
}

test("inbox rows stay compact, and the list and the open issue scroll on their own", async ({ page, browser, baseURL }) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);
  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    const member = await joinAsMember(memberPage, owner);
    const mention = `[@${member.name}](mention://member/${member.id})`;
    const titles = [
      "Short",
      "A considerably longer issue title that cannot fit beside its kind label in a narrow list column",
      "Medium length title for the list",
      "Another long title that keeps going well past the width of a phone screen and then some more",
      "Tiny",
      "Release checklist",
    ];
    const description = Array.from({ length: 60 }, (_, index) => `Paragraph ${index + 1} of a long description.`).join("\n\n");
    const ids: string[] = [];
    for (const title of titles) {
      const created = await write(page, "POST", "/api/issues", owner.id, { title, status_key: "todo", description });
      expect(created.status()).toBe(201);
      const id = (await created.json() as { id: string }).id;
      ids.push(id);
      const comment = await write(page, "POST", `/api/issues/${id}/comments`, owner.id, { body: `${mention} please look at ${title}` });
      expect(comment.status()).toBe(201);
    }

    await memberPage.setViewportSize({ width: 390, height: 844 });
    await memberPage.goto(`/${owner.slug}/inbox`);
    const list = memberPage.getByRole("list", { name: t("inboxTabInbox") });
    await expect(list.getByRole("listitem")).toHaveCount(titles.length);
    const tabs = memberPage.getByRole("group", { name: t("inboxTabsLabel") });
    await expect(tabs.getByRole("button", { name: new RegExp(`^${t("inboxTabInbox")}`, "u") })).toContainText(String(titles.length));
    await expect(memberPage.getByText(t("inboxShortcuts"))).toBeHidden();
    let heights = await rowHeights(list);
    expect(new Set(heights).size, `390px rows ${heights.join(",")}`).toBe(1);
    expect(heights[0]).toBeLessThanOrEqual(96);

    // The narrow issue view offers real buttons to go back and to open the properties.
    await list.getByRole("listitem").first().getByRole("button").first().click();
    const pane = memberPage.getByRole("region", { name: t("inboxIssuePane"), exact: true });
    await expect(pane.getByRole("heading", { level: 1 })).toBeVisible();
    expect(await looksLikeAButton(pane.getByRole("button", { name: t("inboxBackToList"), exact: true }))).toBe(true);
    expect(await looksLikeAButton(pane.getByRole("button", { name: t("issueFields"), exact: true }))).toBe(true);
    await pane.getByRole("button", { name: t("inboxBackToList"), exact: true }).click();

    await memberPage.setViewportSize({ width: 1280, height: 720 });
    await expect(memberPage.getByText(t("inboxShortcuts"))).toBeVisible();
    const selectedTitle = titles[3]!;
    await list.getByRole("listitem").filter({ hasText: selectedTitle }).getByRole("button", { name: new RegExp(selectedTitle, "u") }).click();
    await expect(pane.getByRole("heading", { level: 1, name: selectedTitle })).toBeVisible();
    heights = await rowHeights(list);
    expect(new Set(heights).size, `split rows ${heights.join(",")}`).toBe(1);

    // Reading a long issue scrolls the issue only: the tabs and the selected row stay where they are.
    const toolbar = pane.getByRole("toolbar", { name: t("inboxActionBar") });
    await expect(toolbar).toBeVisible();
    const paneBox = (await pane.boundingBox())!;
    await memberPage.mouse.move(paneBox.x + paneBox.width / 2, Math.min(paneBox.y + paneBox.height / 2, 600));
    for (let step = 0; step < 6; step++) await memberPage.mouse.wheel(0, 1500);
    await expect.poll(() => memberPage.evaluate(() => window.scrollY)).toBe(0);
    await expect(pane.getByText("Paragraph 60 of a long description.")).toBeInViewport();
    expect(await inViewport(memberPage, tabs)).toBe(true);
    expect(await inViewport(memberPage, list.getByRole("listitem").filter({ hasText: selectedTitle }))).toBe(true);
    expect(await inViewport(memberPage, toolbar)).toBe(true);
    const bottomBar = (await memberPage.getByRole("region", { name: t("shellBarLabel"), exact: true }).boundingBox())!;
    const toolbarBox = (await toolbar.boundingBox())!;
    expect(toolbarBox.y + toolbarBox.height).toBeLessThanOrEqual(bottomBar.y);

    // An emptied inbox does not show keyboard hints.
    await memberPage.getByRole("button", { name: t("inboxArchiveAll") }).click();
    await memberPage.getByRole("dialog").getByRole("button", { name: t("inboxArchive"), exact: true }).click();
    await expect(memberPage.getByText(t("inboxEmptyInboxTitle"))).toBeVisible();
    await expect(memberPage.getByText(t("inboxShortcuts"))).toBeHidden();
  } finally {
    await memberContext.close();
  }
});
