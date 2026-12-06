import { readFile } from "node:fs/promises";
import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { account, signUp } from "./support/browser";
import { joinAsMember } from "./support/member";
import { createIssue, description, editDescription, issueLink, workspace } from "./support/work";

const png = {
  name: "pixel.png",
  mimeType: "image/png",
  buffer: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/jXcAAAAASUVORK5CYII=", "base64"),
};
const text = { name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("Release notes\n") };
const svg = {
  name: "diagram.svg",
  mimeType: "image/svg+xml",
  buffer: Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"></svg>'),
};

async function openIssue(page: Page) {
  const owner = await workspace(page);
  await createIssue(page, "Attachment review");
  await issueLink(page, "Attachment review").click();
  // The click navigates on the client; callers reuse page.url() for a second tab.
  await expect(description(page)).toBeVisible();
  return owner;
}

async function upload(root: Page | Locator, file: typeof text) {
  await root.getByLabel(t("issueAttachFiles"), { exact: true }).setInputFiles(file);
  await expect(root.getByRole("button", {
    name: t("issueRemoveNamedAttachment", { name: file.name }),
  })).toBeVisible();
}

function fileLink(page: Page, name: string) {
  return page.getByRole("region", { name: t("issueAttachments"), exact: true }).getByRole("link", { name, exact: true });
}

async function visibleImage(root: Page | Locator) {
  const image = root.getByRole("img", { name: png.name, exact: true });
  await expect(image).toBeVisible();
  await expect.poll(() => image.evaluate((element: HTMLImageElement) => element.naturalWidth)).toBe(1);
}

test("upload an image in a comment, open its thumbnail at full size, download a non-image file", async ({ page }) => {
  await openIssue(page);
  await page.getByPlaceholder(t("issueCommentBody"), { exact: true }).fill("Screenshot below:\n");
  await upload(page, png);
  await upload(page, text);
  await page.getByRole("button", { name: t("issueSend"), exact: true }).click();
  const thumbnail = page.getByRole("button", { name: t("markdownImageOpen", { name: png.name }), exact: true });
  await expect(thumbnail).toBeVisible();
  await expect.poll(() => thumbnail.locator("img").evaluate((element: HTMLImageElement) => element.naturalWidth)).toBe(1);
  // The image takes its own line under the text, and the file list does not repeat it.
  const comment = page.getByRole("article").filter({ hasText: "Screenshot below:" });
  const textBottom = await comment.evaluate(article => {
    const walker = document.createTreeWalker(article, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      if (walker.currentNode.textContent?.includes("Screenshot below:")) {
        const range = document.createRange();
        range.selectNodeContents(walker.currentNode);
        return range.getBoundingClientRect().bottom;
      }
    }
    throw new Error("The comment text is missing");
  });
  expect((await thumbnail.boundingBox())!.y).toBeGreaterThanOrEqual(textBottom);
  const commentFiles = comment.getByRole("list", { name: t("issueAttachments"), exact: true });
  await expect(commentFiles.getByRole("link", { name: text.name, exact: true })).toBeVisible();
  await expect(commentFiles.getByRole("link", { name: png.name, exact: true })).toHaveCount(0);
  await thumbnail.click();
  const viewer = page.getByRole("dialog", { name: png.name });
  await visibleImage(viewer);
  await page.keyboard.press("Escape");
  await expect(viewer).toBeHidden();
  await expect(thumbnail).toBeFocused();
  const downloaded = page.waitForEvent("download");
  await fileLink(page, text.name).click();
  const file = await downloaded;
  expect(file.suggestedFilename()).toBe(text.name);
  expect(await readFile(await file.path())).toEqual(text.buffer);
});

test("a workspace member reads the owner’s attachment and another workspace’s member gets 404", async ({ page, browser, baseURL }) => {
  const owner = await openIssue(page);
  await upload(page, text);
  await page.getByRole("button", { name: t("issueSend"), exact: true }).click();
  const link = fileLink(page, text.name);
  await expect(link).toBeVisible();
  const url = await link.getAttribute("href");
  if (!url) throw new Error("The attachment link has no URL");
  expect((await page.request.get(url)).status()).toBe(200);

  const member = await browser.newContext({ baseURL });
  try {
    const reader = await member.newPage();
    await joinAsMember(reader, owner);
    await issueLink(reader, "Attachment review").click();
    await expect(fileLink(reader, text.name)).toBeVisible();
    const response = await reader.request.get(url);
    expect(response.status()).toBe(200);
    expect(await response.body()).toEqual(text.buffer);
  } finally {
    await member.close();
  }

  const other = await browser.newContext({ baseURL });
  try {
    await signUp(await other.newPage(), account());
    expect((await other.request.get(url)).status()).toBe(404);
  } finally {
    await other.close();
  }
});

test("two editors see a description conflict and overwrite keeps the other editor’s file", async ({ page, browser, baseURL }) => {
  await openIssue(page);
  const other = await browser.newContext({ baseURL, storageState: await page.context().storageState() });
  try {
    const editor = await other.newPage();
    await editor.goto(page.url());
    await editDescription(editor, "Second editor text");
    const first = await editDescription(page, "First editor text");
    await upload(first, png);
    await first.getByRole("button", { name: t("save"), exact: true }).click();
    await expect(fileLink(page, png.name)).toBeVisible();

    await description(editor).getByRole("button", { name: t("save"), exact: true }).click();
    const conflict = editor.getByRole("dialog", { name: t("issueConflict") });
    await expect(conflict).toBeVisible();
    await conflict.getByRole("button", { name: t("issueOverwrite"), exact: true }).click();
    await expect(description(editor).getByRole("button", { name: t("issueEditDescription") })).toBeVisible();
    await expect(description(editor).getByText("Second editor text", { exact: true })).toBeVisible();
    await editor.reload();
    await expect(fileLink(editor, png.name)).toBeVisible();
    await expect(description(editor).getByText("Second editor text", { exact: true })).toBeVisible();

  } finally {
    await other.close();
  }
});

test("a description with an uploaded image shows it", async ({ page }) => {
  await openIssue(page);
  const section = await editDescription(page, "Description with image");
  await upload(section, png);
  await section.getByRole("button", { name: t("save"), exact: true }).click();
  await visibleImage(section);
  await page.reload();
  await visibleImage(section);
});

test("an svg upload is served as a download with nosniff and a sandboxing csp", async ({ page }) => {
  await openIssue(page);
  await upload(page, svg);
  await page.getByRole("button", { name: t("issueSend"), exact: true }).click();
  const link = fileLink(page, svg.name);
  await expect(link).toBeVisible();
  const href = await link.getAttribute("href");
  if (!href) throw new Error("The SVG attachment link has no URL");
  const url = new URL(href, page.url());
  const response = await page.request.get(url.pathname);
  expect(response.status()).toBe(200);
  expect(response.headers()["content-disposition"]).toMatch(/^attachment;/);
  expect(response.headers()["x-content-type-options"]).toBe("nosniff");
  expect(response.headers()["content-security-policy"]).toContain("sandbox");
  expect(await response.body()).toEqual(svg.buffer);
});
