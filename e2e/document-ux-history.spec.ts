import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

test("KB editor ergonomics (formatting toolbar + highlight, slash mermaid/file, block menu, comment tabs) and split-pane rendered version history", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const ws = await workspace(page);

  const created = await write(page, "POST", "/api/docs", ws.id, {
    title: "Editor Ergonomics Spec",
    content: "HighlightTarget\n\nSecond paragraph",
  });
  expect(created.status()).toBe(201);
  const doc = (await created.json()) as { id: string };
  const docUrl = `/${ws.slug}/docs/${doc.id}`;

  await page.goto(docUrl);
  const body = page.getByRole("textbox", { name: t("docContentLabel") });
  await expect(body).toBeVisible();

  // K4: Double-click word -> floating selection toolbar -> apply Bold + Highlight -> persists on reload
  await body.getByText("HighlightTarget", { exact: true }).dblclick();
  const toolbar = page.getByRole("toolbar", { name: t("docSelectionToolbar") });
  await expect(toolbar).toBeVisible();
  await toolbar.getByRole("button", { name: t("docFormatBold") }).click();
  await toolbar.getByRole("button", { name: t("docFormatHighlight") }).click();
  await expect(body.locator("mark")).toContainText("HighlightTarget");
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();

  // K3: Slash alias `/mermaid` inserts a Mermaid code block that renders SVG immediately
  await body.getByText("Second paragraph", { exact: true }).click();
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await page.keyboard.insertText("/mermaid");
  await page.getByRole("option", { name: t("docBlockMermaid"), exact: true }).click();
  await expect(body.locator('[data-rich-media="mermaid"] svg[role="img"]')).toBeVisible();

  // K5 + K3: Hover the Mermaid block, click `+` (add below) to create a paragraph and open the block menu, then upload a file
  await body.locator('[data-rich-media="mermaid"]').hover();
  await page.getByRole("button", { name: t("docBlockAddBelow") }).click();
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("option", { name: t("docBlockFile"), exact: true }).click();
  await (await chooser).setFiles({
    name: "architecture-notes.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("Baton KB attachment\n", "utf8"),
  });
  const attachmentLink = body.locator('a[data-attachment-link="true"]');
  await expect(attachmentLink).toContainText("architecture-notes.txt");
  await expect(attachmentLink).toHaveAttribute("href", /\/api\/attachments\/.*\?download=1$/);
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();

  // K5: Hover first paragraph -> click drag handle -> duplicate block right below
  await body.locator("p").first().hover();
  const handle = page.getByRole("button", { name: t("docBlockHandle") });
  await expect(handle).toBeVisible();
  await handle.click();
  const blockMenu = page.getByRole("menu", { name: t("docBlockMenuLabel") });
  await blockMenu.getByRole("menuitem", { name: t("docBlockDuplicate") }).click();
  await expect(body.locator("mark")).toHaveCount(2);
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();

  // K6: Create two comments, resolve one, verify 未解决 / 已解决 tabs and counts
  const c1 = await write(page, "POST", `/api/docs/${doc.id}/comments`, ws.id, {
    body: "Open discussion item",
  });
  expect(c1.status()).toBe(201);
  const c2 = await write(page, "POST", `/api/docs/${doc.id}/comments`, ws.id, {
    body: "Resolved discussion item",
  });
  expect(c2.status()).toBe(201);
  const c2Row = (await c2.json()) as { id: string };
  await write(page, "PATCH", `/api/docs/${doc.id}/comments/${c2Row.id}`, ws.id, {
    resolved: true,
  });

  await page.getByRole("button", { name: t("docTabComments") + " 1", exact: true }).click();
  const inspector = page.getByRole("complementary", { name: t("docInspectorLabel") });
  const tablist = inspector.getByRole("tablist", { name: t("docCommentsFilterLabel") });
  const openTab = tablist.getByRole("tab", { name: new RegExp(t("docThreadOpen")) });
  const resolvedTab = tablist.getByRole("tab", { name: new RegExp(t("docCommentResolved")) });
  await expect(openTab).toContainText("1");
  await expect(resolvedTab).toContainText("1");
  await expect(inspector.getByText("Open discussion item")).toBeVisible();
  await expect(inspector.getByText("Resolved discussion item")).toHaveCount(0);
  await openTab.press("ArrowRight");
  await expect(resolvedTab).toBeFocused();
  await expect(inspector.getByText("Resolved discussion item")).toBeVisible();

  // K8: Open full-page split-pane rendered version history from ⋯ menu
  await page.getByRole("button", { name: t("moreActions") }).click();
  await page.getByRole("button", { name: t("docTabHistory") }).click();
  await expect(page).toHaveURL(new RegExp(`${docUrl}/history$`));

  const breadcrumb = page.getByRole("navigation", { name: t("docHistoryPageTitle") });
  await expect(breadcrumb.getByRole("link", { name: t("navDocs") })).toBeVisible();
  await expect(breadcrumb.getByRole("link", { name: "Editor Ergonomics Spec" })).toBeVisible();

  const historyList = page.getByRole("complementary", { name: t("docHistoryListLabel") });
  const previewPane = page.getByRole("region", { name: t("docHistoryPreviewLabel") });
  await expect(historyList.getByText(t("docHistoryCurrentShortBadge"))).toBeVisible();
  // Rendered preview displays <mark> highlights and Mermaid SVG (not raw markdown text)
  await expect(previewPane.locator("mark").first()).toBeVisible();
  await expect(previewPane.locator('[data-rich-media="mermaid"] svg[role="img"]')).toBeVisible();

  // Select v1 and restore it -> confirms and redirects back to the document
  await historyList.getByRole("button", { name: /v1/u }).click();
  await expect(previewPane.getByText("HighlightTarget")).toBeVisible();
  await previewPane.getByRole("button", { name: t("docHistoryRestoreVersionAction"), exact: true }).click();
  const confirmDialog = page.getByRole("dialog", { name: t("docRollbackConfirmTitle", { revision: 1 }) });
  await confirmDialog.getByRole("button", { name: t("docRollbackConfirmTitle", { revision: 1 }), exact: true }).click();

  await expect(page).toHaveURL(new RegExp(`${docUrl}$`));
  await expect(body.locator("mark")).toHaveCount(0);
  await expect(body).toContainText("HighlightTarget");
});
