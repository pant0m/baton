import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { controlStack } from "./support/control";
import { joinAsMember } from "./support/member";
import { webUrl } from "./support/ports";
import { observeRealtime } from "./support/realtime";
import { chooseIssueProperty, column, comment, createIssue, issueLink, workspace, write } from "./support/work";

test("a workspace member sees the owner’s issue, move and comment live and can reply", async ({ page, browser }) => {
  const writer = await observeRealtime(page);
  const owner = await workspace(page);
  await writer.connected();

  const alias = new URL(webUrl);
  alias.hostname = "localhost";
  const context = await browser.newContext({ baseURL: alias.origin });
  try {
    const reader = await context.newPage();
    const socket = await observeRealtime(reader);
    const member = await joinAsMember(reader, owner);
    expect(member.email).not.toBe(owner.email);
    await socket.connected();
    await expect(column(reader, t("statusTodo")).getByText(t("issueColumnEmpty"))).toBeVisible();
    await createIssue(page, "Live issue");
    await expect(issueLink(column(reader, t("statusTodo")), "Live issue")).toBeVisible();
    await issueLink(page, "Live issue").click();
    await chooseIssueProperty(page, "issueStatus", t("statusInProgress"));
    const moved = issueLink(column(reader, t("statusInProgress")), "Live issue");
    await expect(moved).toBeVisible();
    await comment(page, "Existing owner comment");
    await moved.click();
    await expect(reader.getByText("Existing owner comment", { exact: true })).toBeVisible();
    await expect(reader.getByText("Live comment", { exact: true })).toHaveCount(0);
    await comment(page, "Live comment");
    const thread = reader.getByRole("article").filter({ hasText: "Live comment" });
    await expect(thread).toBeVisible();
    await thread.getByRole("button", { name: t("commentMoreActions"), exact: true }).click();
    await expect(reader.getByRole("menuitem", { name: t("issueEditComment"), exact: true })).toHaveCount(0);
    await expect(reader.getByRole("menuitem", { name: t("issueDeleteComment"), exact: true })).toHaveCount(0);
    await reader.keyboard.press("Escape");
    await thread.getByRole("button", { name: t("issueReply"), exact: true }).click();
    await reader.getByRole("textbox", { name: t("issueReplyBody"), exact: true }).fill("Member reply");
    await thread.getByRole("button", { name: t("issueSend"), exact: true }).click();
    await expect(page.getByText("Member reply", { exact: true })).toBeVisible();
    const ownerThread = page.getByRole("article").filter({ hasText: "Live comment" });
    await ownerThread.getByRole("button", { name: t("commentMoreActions"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("commentActionPin"), exact: true }).click();
    await expect(reader.getByRole("region", { name: t("commentPinnedHeading"), exact: true })).toContainText("Live comment");
    await expect(thread.getByText(t("commentPinnedBadge"), { exact: true })).toBeVisible();
  } finally {
    await context.close();
  }
});

test("a member sees not found when the owner deletes the issue they have open", async ({ page, browser, baseURL }) => {
  const owner = await workspace(page);
  const title = "Issue open in another session";
  await createIssue(page, title);

  const context = await browser.newContext({ baseURL });
  try {
    const reader = await context.newPage();
    const socket = await observeRealtime(reader);
    await joinAsMember(reader, owner);
    await issueLink(reader, title).click();
    await expect(reader.getByRole("heading", { name: title, exact: true })).toBeVisible();
    await socket.connected();

    const issueUrl = reader.url();
    const documentRequests: string[] = [];
    reader.on("request", request => {
      if (request.isNavigationRequest() && request.frame() === reader.mainFrame()) documentRequests.push(request.url());
    });
    await issueLink(page, title).click();
    await page.getByRole("button", { name: t("issueMoreActions"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("issueDelete"), exact: true }).click();
    const confirmation = page.getByRole("dialog", { name: t("issueConfirmDelete") });
    await confirmation.getByRole("button", { name: t("issueConfirmDelete"), exact: true }).click();

    await expect(page).toHaveURL(`/${owner.slug}/issues`);
    await expect(reader.getByRole("heading", { name: t("issueNotFound"), exact: true })).toBeVisible();
    await expect(reader).toHaveURL(issueUrl);
    expect(documentRequests).toEqual([]);
  } finally {
    await context.close();
  }
});

test("logging out in one tab signs the other tab out", async ({ page }) => {
  const owner = await workspace(page);
  const tab = await page.context().newPage();
  const socket = await observeRealtime(tab);
  await tab.goto(`/${owner.slug}/issues`);
  await socket.connected();
  await page.getByRole("button", { name: t("logout"), exact: true }).click();
  await expect(page).toHaveURL("/login");
  await expect(tab).toHaveURL(/\/login\?next=/);
  await expect(tab.getByLabel(t("email"), { exact: true })).toBeVisible();
});

test("after the server restarts, the offline banner shows and data refreshes on reconnect", async ({ page }) => {
  const socket = await observeRealtime(page);
  let blocked = false;
  let blockedAttempts = 0;
  await page.routeWebSocket(url => url.pathname === "/api/realtime", async route => {
    if (blocked) {
      blockedAttempts++;
      await route.close();
    } else {
      route.connectToServer();
    }
  });
  const owner = await workspace(page);
  await socket.connected();
  const todo = column(page, t("statusTodo"));
  await expect(todo.getByText(t("issueColumnEmpty"))).toBeVisible();
  const banner = page.getByText(t("realtimeDisconnected"), { exact: true });

  blocked = true;
  try {
    await controlStack("stop");
    await expect(banner).toBeVisible();
    await controlStack("start");
    const attemptsAfterStart = blockedAttempts;
    await expect.poll(() => blockedAttempts, { timeout: 10_000 }).toBeGreaterThan(attemptsAfterStart);
    expect(socket.upgrades()).toBe(1);

    const response = await write(page, "POST", "/api/issues", owner.id, { title: "Created while disconnected" });
    expect(response.status()).toBe(201);
    await expect(banner).toBeVisible();
    await expect(issueLink(todo, "Created while disconnected")).toHaveCount(0);
    expect(socket.upgrades()).toBe(1);
  } finally {
    blocked = false;
    await controlStack("start");
  }
  await expect.poll(() => socket.upgrades(), { timeout: 15_000 }).toBe(2);
  await expect(banner).toBeHidden();
  await expect(issueLink(todo, "Created while disconnected")).toBeVisible();
});
