import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { workspace, write } from "./support/work";

test("a member triages the inbox: archive with undo, picked snooze, unsubscribe, auto-archive and archive all", async ({ page, browser, baseURL }) => {
  test.setTimeout(90_000);
  const owner = await workspace(page);
  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    const member = await joinAsMember(memberPage, owner);
    const { user: ownerUser } = await (await page.request.get("/api/me")).json() as { user: { id: string } };
    const titles = ["Triage alpha", "Triage beta", "Triage gamma", "Triage delta", "Triage epsilon"];
    const issues: Record<string, string> = {};
    for (const title of titles) {
      const created = await write(page, "POST", "/api/issues", owner.id, {
        title, status_key: "todo", assignee: { type: "member", id: member.id },
      });
      expect(created.status()).toBe(201);
      issues[title] = (await created.json() as { id: string }).id;
    }
    // The member still follows this issue after handing it back, so the inbox offers to unsubscribe.
    const handedBack = await write(page, "PATCH", `/api/issues/${issues["Triage beta"]}`, owner.id, {
      assignee: { type: "member", id: ownerUser.id },
    });
    expect(handedBack.status()).toBe(200);

    await memberPage.goto(`/${owner.slug}/inbox`);
    const list = memberPage.getByRole("list", { name: t("inboxTabInbox") });
    const row = (title: string) => list.getByRole("listitem").filter({ hasText: title });
    for (const title of titles) await expect(row(title)).toBeVisible();

    // Archiving the open issue opens the one that takes its place; Z brings it back.
    await row("Triage gamma").getByRole("button", { name: /Triage gamma/u }).click();
    const preview = memberPage.getByRole("region", { name: t("inboxIssuePane"), exact: true });
    await expect(preview.getByRole("heading", { level: 1, name: "Triage gamma" })).toBeVisible();
    await memberPage.keyboard.press("e");
    await expect(row("Triage gamma")).toHaveCount(0);
    await expect(preview.getByRole("heading", { level: 1, name: "Triage beta" })).toBeVisible();
    const notice = memberPage.getByRole("status", { name: t("inboxUndoNoticeLabel") });
    await expect(notice).toContainText("Triage gamma");
    await memberPage.keyboard.press("z");
    await expect(row("Triage gamma")).toBeVisible();
    await expect(notice).toHaveCount(0);

    // Snooze until a picked time.
    await row("Triage alpha").getByRole("button", { name: /Triage alpha/u }).click();
    await expect(preview.getByRole("heading", { level: 1, name: "Triage alpha" })).toBeVisible();
    await preview.getByRole("button", { name: t("inboxSnooze") }).click();
    await memberPage.getByRole("menuitem", { name: t("inboxSnoozeCustom") }).click();
    const snoozeDialog = memberPage.getByRole("dialog", { name: t("inboxSnooze") });
    const picked = new Date(Date.now() + 3 * 24 * 60 * 60 * 1000);
    const pad = (value: number) => String(value).padStart(2, "0");
    await snoozeDialog.getByLabel(t("inboxSnoozeTimeLabel")).fill(`${picked.getFullYear()}-${pad(picked.getMonth() + 1)}-${pad(picked.getDate())}T10:30`);
    await snoozeDialog.getByRole("button", { name: t("inboxSnoozeConfirm") }).click();
    await expect(snoozeDialog).toBeHidden();
    await expect(row("Triage alpha")).toHaveCount(0);
    await expect(notice).toContainText("Triage alpha");

    // The member follows the handed-back issue without being responsible for it.
    await row("Triage beta").click({ button: "right" });
    await memberPage.getByRole("menu", { name: t("inboxContextMenu") }).getByRole("menuitem", { name: t("inboxUnsubscribeArchive") }).click();
    await expect(row("Triage beta")).toHaveCount(0);
    await expect(notice).toContainText(t("inboxUnsubscribedNotice", { title: "Triage beta" }));

    // Finishing an issue archives the finishing member's own notifications about it.
    const done = await write(memberPage, "PATCH", `/api/issues/${issues["Triage delta"]}`, owner.id, { status_key: "done" });
    expect(done.status()).toBe(200);
    await memberPage.reload();
    await expect(row("Triage epsilon")).toBeVisible();
    await expect(row("Triage delta")).toHaveCount(0);

    // Archive the rest after confirming the count.
    await memberPage.getByRole("button", { name: t("inboxArchiveAll") }).click();
    const confirm = memberPage.getByRole("dialog", { name: t("inboxArchiveAllTitle", { count: 2 }) });
    await confirm.getByRole("button", { name: t("inboxArchive"), exact: true }).click();
    await expect(confirm).toBeHidden();
    await expect(memberPage.getByText(t("inboxEmptyInboxTitle"))).toBeVisible();
    await memberPage.getByRole("button", { name: t("inboxTabArchived"), exact: true }).first().click();
    const archived = memberPage.getByRole("list", { name: t("inboxTabArchived") });
    for (const title of ["Triage beta", "Triage gamma", "Triage delta", "Triage epsilon"]) {
      await expect(archived.getByRole("listitem").filter({ hasText: title })).toBeVisible();
    }
  } finally {
    await memberContext.close();
  }
});
