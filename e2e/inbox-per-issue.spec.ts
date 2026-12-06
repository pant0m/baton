import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { workspace, write } from "./support/work";

test("the inbox holds one row per issue: open, reply, archive to the next row, undo, and only the finisher's row leaves", async ({ page, browser, baseURL }) => {
  test.setTimeout(90_000);
  const owner = await workspace(page);
  const { user: ownerUser } = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };
  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    const member = await joinAsMember(memberPage, owner);
    const create = async (title: string) => {
      const created = await write(page, "POST", "/api/issues", owner.id, { title, status_key: "todo" });
      expect(created.status()).toBe(201);
      return (await created.json() as { id: string }).id;
    };
    const busy = await create("Grouped release notes");
    const other = await create("Separate follow-up");
    const mention = (person: { id: string; name: string }) => `[@${person.name}](mention://member/${person.id})`;
    for (const text of ["Draft is up", "Added the changelog", "Please check the wording"]) {
      const comment = await write(page, "POST", `/api/issues/${busy}/comments`, owner.id, { body: `${mention(member)} ${text}` });
      expect(comment.status()).toBe(201);
    }
    const followUp = await write(page, "POST", `/api/issues/${other}/comments`, owner.id, { body: `${mention(member)} One more thing` });
    expect(followUp.status()).toBe(201);

    await memberPage.goto(`/${owner.slug}/inbox`);
    const list = memberPage.getByRole("list", { name: t("inboxTabInbox") });
    const row = (title: string) => list.getByRole("listitem").filter({ hasText: title });
    await expect(list.getByRole("listitem")).toHaveCount(2);
    await expect(row("Grouped release notes")).toContainText(t("inboxRowCount", { count: 3 }));

    // Opening the row shows the issue at the latest mention and reads the row without removing it.
    await row("Grouped release notes").getByRole("button", { name: /Grouped release notes/u }).click();
    const pane = memberPage.getByRole("region", { name: t("inboxIssuePane"), exact: true });
    await expect(pane.getByRole("heading", { level: 1, name: "Grouped release notes" })).toBeVisible();
    await expect(pane.locator('article[data-highlighted="true"]')).toContainText("Please check the wording");
    await expect(row("Grouped release notes")).toBeVisible();

    await pane.getByRole("textbox", { name: t("issueCommentBody"), exact: true }).fill("Wording looks good to me");
    await pane.getByRole("button", { name: t("issueSend"), exact: true }).click();
    await expect(pane.getByText("Wording looks good to me")).toBeVisible();

    // The action group stays clear of the bottom bar and of the floating quick chat button.
    const group = pane.getByRole("toolbar", { name: t("inboxActionBar") });
    const chrome = [
      memberPage.getByRole("region", { name: t("shellBarLabel"), exact: true }),
      memberPage.getByRole("button", { name: t("quickChatLauncher"), exact: true }),
    ];
    for (const width of [1280, 768, 390]) {
      await memberPage.setViewportSize({ width, height: 720 });
      await expect(group).toBeVisible();
      const box = (await group.boundingBox())!;
      for (const part of chrome) {
        const other = await part.isVisible() ? await part.boundingBox() : null;
        if (!other) continue;
        const apart = box.y + box.height <= other.y || other.y + other.height <= box.y
          || box.x + box.width <= other.x || other.x + other.width <= box.x;
        expect(apart, `${width}px: ${part.toString()}`).toBe(true);
      }
    }
    await memberPage.setViewportSize({ width: 1280, height: 720 });

    // Archiving from the bar opens the next row; Z brings the issue back.
    const bar = pane.getByRole("toolbar", { name: t("inboxActionBar") });
    await bar.getByRole("button", { name: t("inboxArchive"), exact: true }).click();
    await expect(row("Grouped release notes")).toHaveCount(0);
    await expect(pane.getByRole("heading", { level: 1, name: "Separate follow-up" })).toBeVisible();
    await memberPage.keyboard.press("z");
    await expect(row("Grouped release notes")).toBeVisible();

    // The owner finishing the issue leaves the member's row alone; the member finishing it removes it.
    const ownerMention = await write(memberPage, "POST", `/api/issues/${busy}/comments`, owner.id, { body: `${mention(ownerUser)} Ready to close` });
    expect(ownerMention.status()).toBe(201);
    const ownerDone = await write(page, "PATCH", `/api/issues/${other}`, owner.id, { status_key: "done" });
    expect(ownerDone.status()).toBe(200);
    await memberPage.reload();
    await expect(row("Separate follow-up")).toBeVisible();
    const memberDone = await write(memberPage, "PATCH", `/api/issues/${busy}`, owner.id, { status_key: "done" });
    expect(memberDone.status()).toBe(200);
    await memberPage.reload();
    await expect(row("Grouped release notes")).toHaveCount(0);
    await expect(row("Separate follow-up")).toBeVisible();

    await page.goto(`/${owner.slug}/inbox`);
    await expect(page.getByRole("list", { name: t("inboxTabInbox") }).getByRole("listitem").filter({ hasText: "Grouped release notes" })).toBeVisible();
  } finally {
    await memberContext.close();
  }
});
