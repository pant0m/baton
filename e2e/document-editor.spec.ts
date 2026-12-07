import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

async function openDoc(page: Page, content: string) {
  const ws = await workspace(page);
  const response = await write(page, "POST", "/api/docs", ws.id, {
    title: "Editor checks",
    content,
  });
  expect(response.status()).toBe(201);
  const doc = (await response.json()) as { id: string };
  const path = "/" + ws.slug + "/docs/" + doc.id;
  const start = performance.now();
  await page.goto(path);
  const body = page.getByRole("textbox", { name: t("docContentLabel") });
  await expect(body).toBeVisible();
  return { ws, doc, body, path, opened: performance.now() - start };
}

test("large rich document opens, accepts typing and refreshes a clean body", async ({
  page,
}) => {
  const chunk =
    "| Name | Value |\n|---|---|\n| **item** | 123 |\n\n```ts\n" +
    "const value = 1234567890;\n".repeat(52) +
    "```\n\n";
  const content =
    "First paragraph\n\n" +
    chunk.repeat(Math.ceil(200_000 / chunk.length)) +
    "Last paragraph";
  const { ws, doc, body, opened } = await openDoc(page, content);
  const acknowledgement = page.waitForResponse(
    (response) =>
      response.request().method() === "PATCH" &&
      new URL(response.url()).pathname === "/api/docs/" + doc.id,
  );
  const first = body.getByText("First paragraph", { exact: true });
  await first.click();
  // On a loaded machine the editor can restore its own selection after Home, so wait until the caret is at the start.
  await expect(async () => {
    await page.keyboard.press("Home");
    expect(await first.evaluate(paragraph => {
      const selection = getSelection();
      if (!selection?.isCollapsed || !selection.anchorNode || !paragraph.contains(selection.anchorNode)) return false;
      const before = document.createRange();
      before.setStart(paragraph, 0);
      before.setEnd(selection.anchorNode, selection.anchorOffset);
      return before.toString() === "";
    })).toBe(true);
  }).toPass();
  const start = performance.now();
  await page.keyboard.insertText("Typed ");
  await expect(
    body.getByText("Typed First paragraph", { exact: true }),
  ).toBeVisible();
  const typed = performance.now() - start;
  console.log(
    `document performance: ${Buffer.byteLength(content)} bytes, open ${opened.toFixed(0)} ms, input ${typed.toFixed(0)} ms`,
  );
  expect(opened).toBeLessThan(5000);
  expect(typed).toBeLessThan(500);
  const saved = await acknowledgement;
  expect(saved.ok()).toBe(true);
  expect(await saved.json()).toMatchObject({
    revision: 2,
    content: "Typed " + content,
  });
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();
  const changed = await write(page, "PATCH", "/api/docs/" + doc.id, ws.id, {
    expected_revision: 2,
    content: "Remote update",
  });
  expect(changed.ok()).toBe(true);
  await expect(body).toHaveText("Remote update");
});

test("Chromium composition defers autosave and concurrent refresh", async ({
  page,
}) => {
  const { ws, doc, body } = await openDoc(page, "first\n\nanchor\n\nsecond");
  const writes: string[] = [];
  page.on("request", (r) => {
    if (r.method() === "PATCH" && r.url().endsWith("/api/docs/" + doc.id))
      writes.push(r.postData() ?? "");
  });
  await body.getByText("first").click();
  await page.keyboard.press("End");
  const ime = await page.context().newCDPSession(page);
  await ime.send("Input.imeSetComposition", {
    text: "输入",
    selectionStart: 2,
    selectionEnd: 2,
  });
  const concurrent = await write(page, "PATCH", "/api/docs/" + doc.id, ws.id, {
    expected_revision: 1,
    content: "first\n\nanchor\n\nremote",
  });
  expect(concurrent.ok()).toBe(true);
  await page.waitForTimeout(1650);
  expect(writes).toHaveLength(0);
  await expect(body).toContainText("second");
  await ime.send("Input.insertText", { text: "输入" });
  await expect(body).toHaveText("first输入anchorremote");
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();
  expect(writes).toHaveLength(1);
});

test("rich previews, workspace chips, image paste and drop survive save and reload", async ({
  page,
}) => {
  const { doc, ws, body, path } = await openDoc(
    page,
    "```mermaid\ngraph TD\nA-->B\n```\n\n```html\n<html><body><h1>Preview</h1></body></html>\n```\n\nLast",
  );
  await expect(body.locator('iframe[sandbox="allow-scripts"]')).toBeVisible();
  await expect(
    body.locator('[data-rich-media="mermaid"] svg[role="img"]'),
  ).toBeVisible();
  await body.getByText("Last", { exact: true }).click();
  await page.keyboard.press("End");
  const issueResponse = await write(page, "POST", "/api/issues", ws.id, {
    title: "Chip target",
  });
  expect(issueResponse.ok()).toBe(true);
  const issue = (await issueResponse.json()) as { id: string };
  for (const [kind, url] of [
    ["doc", path],
    ["issue", "/" + ws.slug + "/issues/" + issue.id],
  ]) {
    await body.evaluate((el, path) => {
      const clipboard = new DataTransfer();
      clipboard.setData("text/plain", new URL(path!, location.origin).href);
      el.dispatchEvent(
        new ClipboardEvent("paste", {
          bubbles: true,
          cancelable: true,
          clipboardData: clipboard,
        }),
      );
    }, url);
    await expect(
      body.locator('[data-mention-kind="' + kind + '"]'),
    ).toBeVisible();
  }
  for (const [i, action] of ["paste", "drop"].entries()) {
    await body.evaluate((el, action) => {
      const data = new DataTransfer();
      const bytes = Uint8Array.from(
        atob(
          "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+nmX8AAAAASUVORK5CYII=",
        ),
        (c) => c.charCodeAt(0),
      );
      data.items.add(new File([bytes], "pixel.png", { type: "image/png" }));
      const rect = el.getBoundingClientRect();
      const event =
        action === "paste"
          ? new ClipboardEvent("paste", {
              bubbles: true,
              cancelable: true,
              clipboardData: data,
            })
          : new DragEvent("drop", {
              bubbles: true,
              cancelable: true,
              dataTransfer: data,
              clientX: rect.left + 8,
              clientY: rect.top + 5,
            });
      el.dispatchEvent(event);
    }, action);
    await expect(body.locator('img[src*="/api/attachments/"]')).toHaveCount(
      i + 1,
    );
  }
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();
  await body.focus();
  await page.keyboard.press("Control+End");
  await page.keyboard.press("Enter");
  await page.keyboard.insertText("/");
  const chooser = page.waitForEvent("filechooser");
  await page
    .getByRole("option", { name: t("docBlockImage"), exact: true })
    .click();
  await (
    await chooser
  ).setFiles({
    name: "third.png",
    mimeType: "image/png",
    buffer: Buffer.from(
      "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+nmX8AAAAASUVORK5CYII=",
      "base64",
    ),
  });
  await expect(body.locator('img[src*="/api/attachments/"]')).toHaveCount(3);
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();
  await page.reload();
  await expect(body.locator('img[src*="/api/attachments/"]')).toHaveCount(3);
  const detail = await page.request.get("/api/docs/" + doc.id, {
    headers: { "X-Workspace-ID": ws.id },
  });
  const saved = (await detail.json()) as { content: string; revision: number };
  expect(saved.content).toContain("mention://issue/" + issue.id);
  const uploaded = new URL(
    (await body
      .locator('img[src*="/api/attachments/"]')
      .first()
      .getAttribute("src"))!,
    page.url(),
  ).pathname;
  await write(page, "PATCH", "/api/docs/" + doc.id, ws.id, {
    expected_revision: saved.revision,
    content: saved.content + "\n\n[Original](" + uploaded + ")",
  });
  await expect(body.getByRole("link", { name: "Original" })).toHaveAttribute(
    "href",
    uploaded + "?download=1",
  );
});

test("selection comments highlight rich text and detach after deletion", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1100, height: 800 });
  const { body } = await openDoc(page, "First **bold** text\n\nLast");
  await body.getByText("bold", { exact: true }).dblclick();
  await page
    .getByRole("button", { name: t("docSelectionComment"), exact: true })
    .click();
  const inspector = page.getByRole("complementary", { name: t("docInspectorLabel") });
  const draft = inspector.getByRole("group", {
    name: t("docCommentPopoverTitle"),
  });
  await expect(draft.locator("blockquote")).toHaveText("bold");
  await expect(body.locator("[data-thread-draft]")).toHaveText("bold");
  const composer = draft.getByPlaceholder(t("docCommentBodyLabel"));
  await expect(composer).toBeFocused();
  await composer.fill("Discuss wording");
  await composer.press("Enter");
  await expect(draft).toBeHidden();
  const mark = body.locator("[data-thread]");
  await expect(mark).toHaveText("bold");
  const header = page.getByRole("button", { name: t("docTabComments") + " 1", exact: true });
  await expect(header).toHaveAttribute("aria-expanded", "true");
  await page.getByRole("button", { name: t("close"), exact: true }).click();
  await expect(header).toHaveAttribute("aria-expanded", "false");
  await mark.click();
  await expect(inspector.getByText("Discuss wording", { exact: true })).toBeVisible();
  await inspector.getByRole("button", { name: t("docCommentReply"), exact: true }).click();
  const reply = inspector.getByPlaceholder(t("docCommentBodyLabel"));
  await reply.fill("Agreed");
  await reply.press("ControlOrMeta+Enter");
  await expect(inspector.getByText("Agreed", { exact: true })).toBeVisible();
  await expect(header).toBeVisible();
  await mark.dblclick();
  await page.keyboard.press("Backspace");
  await expect(mark).toHaveCount(0);
  await expect(
    page.getByText(t("docCommentDetached"), { exact: true }),
  ).toBeVisible();
});

test("solo doc chips save the canonical reference without a display title", async ({ page }) => {
  const { doc, body, path } = await openDoc(page, "body");
  await body.focus();
  await page.keyboard.press("End");
  const patch = page.waitForRequest(r => r.method() === "PATCH" && r.url().endsWith(doc.id));
  await body.evaluate((el, path) => {
    const data = new DataTransfer();
    data.setData("text/plain", new URL(path, location.origin).href);
    el.dispatchEvent(new ClipboardEvent("paste", {clipboardData: data, bubbles: true, cancelable: true}));
  }, path);
  await expect(body.getByText("Editor checks")).toBeVisible();
  expect((await patch).postDataJSON().content).toContain("[doc](mention://doc/" + doc.id + ")");
});

test("solo drafts survive navigation and reload while saves are unavailable", async ({ page }) => {
  const { ws, doc, body, path } = await openDoc(page, "original");
  await write(page, "POST", "/api/docs", ws.id, { title: "Neighbour", content: "other" });
  await page.route("**/api/docs/" + doc.id, route => route.request().method() === "PATCH" ? route.abort() : route.continue());
  await body.fill("unsaved device text");
  await page.getByRole("link", { name: "Neighbour" }).click();
  await expect(body).toHaveText("other");
  expect(await page.evaluate(() => !dispatchEvent(new Event("beforeunload", { cancelable: true })))).toBe(true);
  await page.reload();
  await page.goto(path);
  await expect(page.getByText("unsaved device text", { exact: true })).toBeVisible();
  await page.unroute("**/api/docs/" + doc.id);
  await page.getByRole("button", { name: t("restoreLocalDraft") }).click();
  await expect(page.getByText(t("docSaved"), {exact: true})).toBeVisible();
  await expect(page.locator("details pre")).toHaveCount(0);
  await page.reload();
  await expect(body).toHaveText("unsaved device text");
  await expect(page.locator("details pre")).toHaveCount(0);
});

test("solo conflict copies survive closing the tab and can be discarded", async ({ page, context }) => {
  const { doc, ws, body, path } = await openDoc(page, "original");
  await body.fill("local conflict draft");
  expect((await write(page, "PATCH", "/api/docs/" + doc.id, ws.id, {expected_revision: 1, content: "remote version"})).ok()).toBe(true);
  await page.getByRole("button", { name: t("docConflictReloadLatest") }).click();
  await expect(body).toHaveText("remote version");
  await page.close();
  const reopened = await context.newPage();
  await reopened.goto(path);
  await expect(reopened.getByText("local conflict draft", {exact: true})).toBeVisible();
  await reopened.getByRole("button", {name: /丢弃草稿|Discard draft/u}).click();
  await reopened.reload();
  await expect(reopened.getByLabel(t("docContentLabel"))).toHaveText("remote version");
  await expect(reopened.getByText("local conflict draft")).toHaveCount(0);
});

test("solo body refresh maps cursor and local undo across a merged save", async ({ page }) => {
  const { ws, doc, body } = await openDoc(page, "first\n\na\n\nmiddle\n\nb\n\nlast");
  await body.getByText("middle").click();
  await page.keyboard.press("Home");
  await page.keyboard.insertText("local ");
  expect((await write(page, "PATCH", "/api/docs/" + doc.id, ws.id, {
    expected_revision: 1, content: "first changed\n\na\n\nmiddle\n\nb\n\nlast",
  })).ok()).toBe(true);
  await expect(body).toHaveText("first changedalocal middleblast");
  expect(await page.evaluate(() => [getSelection()?.focusNode?.textContent, getSelection()?.focusOffset])).toEqual(["local middle", 6]);
  expect((await write(page, "PATCH", "/api/docs/" + doc.id, ws.id, {
    expected_revision: 3, content: "first changed\n\na\n\nlocal middle\n\nb\n\nlast changed",
  })).ok()).toBe(true);
  await expect(body).toHaveText("first changedalocal middleblast changed");
  expect(await page.evaluate(() => [getSelection()?.focusNode?.textContent, getSelection()?.focusOffset])).toEqual(["local middle", 6]);
  await page.keyboard.press("ControlOrMeta+z");
  await expect(body).toHaveText("first changedamiddleblast changed");
});

test("solo trailing title whitespace creates no revision", async ({ page }) => {
  const { doc } = await openDoc(page, "body");
  const requests: string[] = [];
  page.on("request", r => { if (r.method() === "PATCH" && r.url().endsWith(doc.id)) requests.push(r.postData()!); });
  await page.getByLabel(t("docTitleLabel"), {exact:true}).fill("Editor checks ");
  await page.waitForTimeout(3200);
  expect(requests).toEqual([]);
  await expect(page.locator("article").getByRole("alert")).toHaveCount(0);
});

test("discussions jump to the selected repeat and to unique legacy markdown quotes", async ({ page }) => {
  const { ws, doc, body } = await openDoc(page, "first **repeat** here\n\nsecond **repeat** there\n\nlegacy *formatted* quote");
  await body.getByText("repeat", { exact: true }).last().dblclick();
  await page.getByRole("button", { name: t("docSelectionComment") }).click();
  await page.getByLabel(t("docCommentBodyLabel")).fill("Selected repeat");
  await page.getByRole("button", { name: t("docCommentSubmit") }).click();
  await expect(body.locator("p").filter({has: page.locator("[data-thread]")})).toContainText("second");
  expect((await write(page, "PATCH", "/api/docs/" + doc.id, ws.id, {expected_revision: 1,
    content: "added paragraph\n\nfirst **repeat** here\n\nsecond **repeat** there\n\nlegacy *formatted* quote",
  })).ok()).toBe(true);
  await expect(body).toContainText("added paragraph");
  await expect(body.locator("p").filter({has: page.locator("[data-thread]")})).toContainText("second");
  await write(page, "POST", "/api/docs/" + doc.id + "/comments", ws.id, {body: "Old discussion", anchor_quote: "legacy *formatted* quote"});
  await expect(body.locator("[data-thread]").filter({ hasText: "formatted" })).toBeVisible();
  await page.evaluate(() => {
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function(options) {
      document.documentElement.dataset.jumpedTo = this.closest("p")?.textContent ?? "";
      original.call(this, options);
    };
  });
  const thread = await body.locator("[data-thread]").filter({ hasText: "repeat" }).getAttribute("data-thread");
  const jump = page.locator(`[id="thread-${thread}"]`)
    .getByRole("button", {name: /跳转到原文|Jump to passage/u});
  await jump.click();
  await expect(page.locator("html")).toHaveAttribute("data-jumped-to", "second repeat there");
});

test("move dialog can immediately return a document to the root", async ({ page }) => {
  const { doc, ws } = await openDoc(page, "moving");
  await write(page, "POST", "/api/docs", ws.id, { title: "Project notes" });
  for (const targetLabel of ["Project notes", t("docsFolderRootOption")]) {
    await page.getByRole("button", { name: t("docMore") }).click();
    await page.getByRole("button", { name: t("docMoveAction") }).click();
    const dialog = page.getByRole("dialog");
    const listbox = dialog.getByRole("listbox", { name: t("docsDocMoveDestinationLabel") });
    await listbox.getByRole("option", { name: targetLabel, exact: true }).click();
    await dialog.getByRole("button", { name: t("docMoveSubmit") }).click();
    await expect(dialog).toBeHidden();
    const link = page.getByRole("complementary", { name: t("docsSidebarLabel") }).locator('a[href$="/' + doc.id + '"]');
    await expect(link.locator("..")).toHaveCSS("padding-left", targetLabel === "Project notes" ? "12px" : "0px");
  }
});

test("solo rename sends one title change and surfaces conflict on stale revision", async ({ page }) => {
  const { doc, ws, body } = await openDoc(page, "initial");
  const writes: unknown[] = [];
  page.on("request", r => { if (r.method() === "PATCH" && r.url().endsWith(doc.id)) writes.push(r.postDataJSON()); });
  await page.getByLabel(t("docTitleLabel"), {exact:true}).fill("Renamed");
  expect((await write(page, "PATCH", "/api/docs/" + doc.id, ws.id, {expected_revision: 1, content: "peer body"})).ok()).toBe(true);
  await expect(page.getByRole("button", { name: t("docConflictReloadLatest") })).toBeVisible();
  expect(writes).toEqual([{expected_revision: 1, title: "Renamed"}]);
  await page.getByRole("button", { name: t("docConflictReloadLatest") }).click();
  await expect(body).toHaveText("peer body");
  await expect(page.getByText("Renamed", { exact: true })).toBeVisible();
});
