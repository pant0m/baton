import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { verifyEmail } from "./support/browser";
import { webUrl } from "./support/ports";
import { controlServer, observeRealtime } from "./support/realtime";
import { column, comment, createIssue, issueLink, workspace, write } from "./support/work";

test("a second browser context sees a new issue, a status change and a new comment without reloading", async ({ page, browser }) => {
  const writer = await observeRealtime(page);
  const owner = await workspace(page);
  await writer.connected();

  const alias = new URL(webUrl);
  alias.hostname = "localhost";
  const context = await browser.newContext({ baseURL: alias.origin });
  try {
    const reader = await context.newPage();
    const socket = await observeRealtime(reader);
    const path = `/${owner.slug}/issues`;
    await reader.goto(path);
    await expect(reader).toHaveURL(`/login?next=${encodeURIComponent(path)}`);
    await verifyEmail(reader, owner.email);
    await expect(reader).toHaveURL(path);
    await socket.connected();
    await expect(column(reader, t("statusTodo")).getByText(t("issueColumnEmpty"))).toBeVisible();
    await createIssue(page, "Live issue");
    await expect(issueLink(column(reader, t("statusTodo")), "Live issue")).toBeVisible();
    await issueLink(page, "Live issue").click();
    await page.getByLabel(t("issueStatus"), { exact: true }).selectOption("in_progress");
    const moved = issueLink(column(reader, t("statusInProgress")), "Live issue");
    await expect(moved).toBeVisible();
    await moved.click();
    await expect(reader.getByRole("textbox", { name: t("issueCommentBody") })).toBeVisible();
    await comment(page, "Live comment");
    await expect(reader.getByText("Live comment", { exact: true })).toBeVisible();
  } finally {
    await context.close();
  }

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
  const owner = await workspace(page);
  await socket.connected();
  const todo = column(page, t("statusTodo"));
  await expect(todo.getByText(t("issueColumnEmpty"))).toBeVisible();
  const banner = page.getByText(t("realtimeDisconnected"), { exact: true });

  await controlServer("stop");
  try {
    await expect(banner).toBeVisible();
  } finally {
    await socket.blockUpgrades(true);
    await controlServer("start");
  }

  // Publish before the browser can reconnect so only a resync can recover this write.
  try {
    const response = await write(page, "POST", "/api/issues", owner.id, { title: "Created while disconnected" });
    expect(response.status()).toBe(201);
    await expect(banner).toBeVisible();
    await expect(issueLink(todo, "Created while disconnected")).toHaveCount(0);
  } finally {
    await socket.blockUpgrades(false);
  }
  await expect(banner).toBeHidden({ timeout: 15_000 });
  await expect(issueLink(todo, "Created while disconnected")).toBeVisible();
});
