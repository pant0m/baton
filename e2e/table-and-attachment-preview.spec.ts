import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { uploadAttachment, workspace, write } from "./support/work";

const csv = { name: "people.csv", mimeType: "text/csv", buffer: Buffer.from('name,score\n"Lee, Ada",10\nGrace,9\nLin,100\n') };
const markup = {
  name: "widget.html", mimeType: "text/html",
  buffer: Buffer.from('<h1 id="injected">Injected</h1><script>window.previewRan = true</script>\n'),
};
// 1,000 lines of 81 bytes is past the 64 KiB preview limit.
const log = { name: "server.log", mimeType: "text/plain", buffer: Buffer.from(`${"x".repeat(80)}\n`.repeat(1000)) };

async function issueWithComment(page: Page, title: string, comment: { body: string; attachment_ids?: string[] }, owner: { id: string; slug: string }) {
  const created = await write(page, "POST", "/api/issues", owner.id, { title });
  expect(created.status()).toBe(201);
  const issue = await created.json() as { id: string; identifier: string };
  const posted = await write(page, "POST", `/api/issues/${issue.id}/comments`, owner.id, comment);
  expect(posted.status()).toBe(201);
  await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
  await expect(page.getByRole("heading", { name: title })).toBeVisible();
}

function columnText(table: Locator, column: number) {
  return () => table.locator(`tbody tr td:nth-child(${column + 1})`).allTextContents();
}

test("a Markdown table expands into a dialog that sorts, filters and copies TSV", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const owner = await workspace(page);
  await issueWithComment(page, "Table review", {
    body: ["Release scores:", "", "| Service | Score | Notes |", "| --- | ---: | --- |",
      "| api | 10 | `p95` ok |", "| web | 9 | [dashboard](https://example.test/d) |", "| worker | 100 | queue |"].join("\n"),
  }, owner);

  const inline = page.getByRole("table").filter({ hasText: "worker" });
  await inline.hover();
  const expand = page.getByRole("button", { name: t("richMediaTableExpand"), exact: true });
  await expect(expand).toBeVisible();
  await expand.click();
  const dialog = page.getByRole("dialog", { name: t("richMediaTableTitle"), exact: true });
  const table = dialog.getByRole("table", { name: t("richMediaTableTitle"), exact: true });
  const services = columnText(table, 1);
  await expect.poll(services).toEqual(["api", "web", "worker"]);
  await expect.poll(columnText(table, 0)).toEqual(["1", "2", "3"]);
  await expect(table.getByRole("link", { name: "dashboard", exact: true })).toHaveAttribute("href", "https://example.test/d");
  await expect(table.locator("code", { hasText: "p95" })).toBeVisible();

  const score = table.getByRole("button", { name: "Score", exact: true });
  await score.click();
  await expect(table.getByRole("columnheader", { name: "Score", exact: true })).toHaveAttribute("aria-sort", "ascending");
  await expect.poll(services).toEqual(["web", "api", "worker"]);
  await score.click();
  await expect.poll(services).toEqual(["worker", "api", "web"]);
  await score.click();
  await expect.poll(services).toEqual(["api", "web", "worker"]);

  await dialog.getByRole("searchbox", { name: t("richMediaTableFilter"), exact: true }).fill("WOR");
  await expect.poll(services).toEqual(["worker"]);
  await expect(dialog.getByText(t("richMediaTableRowCount", { shown: 1, total: 3 }), { exact: true })).toBeVisible();
  await dialog.getByRole("button", { name: t("richMediaTableCopyTsv"), exact: true }).click();
  await expect(dialog.getByRole("button", { name: t("richMediaCopied"), exact: true })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("Service\tScore\tNotes\nworker\t100\tqueue");

  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(expand).toBeFocused();
});

test("text and CSV attachments open as source previews with copy and download", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const owner = await workspace(page);
  const [people, widget, server] = [
    await uploadAttachment(page, owner.id, csv), await uploadAttachment(page, owner.id, markup), await uploadAttachment(page, owner.id, log),
  ];
  const response = await page.request.get(`/api/attachments/${widget.id}/preview`);
  expect(response.status()).toBe(200);
  expect(response.headers()["content-type"]).toBe("application/json");
  expect(response.headers()["cache-control"]).toBe("private, no-store");
  expect(response.headers()["x-content-type-options"]).toBe("nosniff");
  expect(await response.json()).toMatchObject({ kind: "text", content: markup.buffer.toString(), truncated: false });

  await issueWithComment(page, "Preview review", {
    body: `Inline link: [${markup.name}](/api/attachments/${widget.id})`, attachment_ids: [people.id, widget.id, server.id],
  }, owner);
  const files = page.getByRole("region", { name: t("issueAttachments"), exact: true });

  await files.getByRole("button", { name: t("attachmentPreviewOpen", { name: csv.name }), exact: true }).click();
  let dialog = page.getByRole("dialog", { name: csv.name, exact: true });
  const table = dialog.getByRole("table", { name: csv.name, exact: true });
  await expect.poll(columnText(table, 1)).toEqual(["Lee, Ada", "Grace", "Lin"]);
  await table.getByRole("button", { name: "score", exact: true }).click();
  await expect.poll(columnText(table, 1)).toEqual(["Grace", "Lee, Ada", "Lin"]);
  await dialog.getByRole("button", { name: t("attachmentPreviewRawView"), exact: true }).click();
  await expect(dialog.getByRole("region", { name: csv.name, exact: true })).toContainText('"Lee, Ada",10');
  await expect(dialog.getByRole("link", { name: t("attachmentPreviewDownload"), exact: true }))
    .toHaveAttribute("href", `/api/attachments/${people.id}?download=1`);
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();

  await page.locator("p", { hasText: "Inline link:" })
    .getByRole("button", { name: t("attachmentPreviewOpen", { name: markup.name }), exact: true }).click();
  dialog = page.getByRole("dialog", { name: markup.name, exact: true });
  await expect(dialog.getByRole("region", { name: markup.name, exact: true })).toContainText('<h1 id="injected">Injected</h1>');
  await expect(page.locator("#injected")).toHaveCount(0);
  expect(await page.evaluate(() => (window as { previewRan?: boolean }).previewRan)).toBeUndefined();
  await dialog.getByRole("button", { name: t("attachmentPreviewCopy"), exact: true }).click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(markup.buffer.toString());
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();

  await files.getByRole("button", { name: t("attachmentPreviewOpen", { name: log.name }), exact: true }).click();
  dialog = page.getByRole("dialog", { name: log.name, exact: true });
  await expect(dialog.getByRole("link", { name: t("attachmentPreviewDownloadFull"), exact: true }))
    .toHaveAttribute("href", `/api/attachments/${server.id}?download=1`);
  await expect(dialog.getByRole("region", { name: log.name, exact: true }).locator("pre").first()).toContainText("810");
});
