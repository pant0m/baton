import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

async function apiWrite<T>(
  page: Page,
  method: "POST" | "PATCH" | "PUT" | "DELETE",
  wsId: string,
  endpoint: string,
  data?: object,
): Promise<T> {
  const res = await write(page, method, endpoint, wsId, data);
  if (!res.ok()) {
    throw new Error(`${method} ${endpoint} -> ${res.status()} ${await res.text()}`);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

test.use({ viewport: { width: 1440, height: 920 } });

test("quick status dialog lists every status, slash menu supports pinyin, long doc discussions fold, and list items expose drag handles", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const ws = await workspace(page);

  // =========================================================================
  // 1. Quick status dialog (S) on task detail lists all workflow statuses,
  //    marks & focuses the current status, and closes with no request on no-op.
  // =========================================================================
  const createdIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", ws.id, "/api/issues", {
    title: "Status dialog verification task",
    status_key: "in_progress",
  });
  await page.goto(`/${ws.slug}/issues/${createdIssue.identifier}`);
  await expect(page.getByRole("heading", { level: 1, name: "Status dialog verification task" })).toBeVisible();

  const patchUrls: string[] = [];
  page.on("request", (req) => {
    if (req.method() === "PATCH" && req.url().includes(`/api/issues/${createdIssue.id}`)) {
      patchUrls.push(req.url());
    }
  });

  await page.keyboard.press("s");
  const statusDialog = page.getByRole("dialog", {
    name: t("triageStatusTitle", { identifier: createdIssue.identifier }),
  });
  await expect(statusDialog).toBeVisible();

  const currentBtn = statusDialog.getByRole("button", { name: t("statusInProgress"), exact: true });
  await expect(currentBtn).toBeVisible();
  await expect(currentBtn).toHaveAttribute("aria-current", "true");
  await expect(currentBtn).toBeFocused();
  await expect(statusDialog.getByRole("button", { name: t("statusTodo"), exact: true })).toBeVisible();
  await expect(statusDialog.getByRole("button", { name: t("statusDone"), exact: true })).toBeVisible();

  // Choosing the current status closes the dialog without issuing any PATCH request.
  await currentBtn.click();
  await expect(statusDialog).toBeHidden();
  expect(patchUrls).toHaveLength(0);

  // Re-opening and choosing Done sends the status update.
  await page.keyboard.press("s");
  await expect(statusDialog).toBeVisible();
  const patchResponse = page.waitForResponse(
    (res) => res.request().method() === "PATCH" && res.url().includes(`/api/issues/${createdIssue.id}`),
  );
  await statusDialog.getByRole("button", { name: t("statusDone"), exact: true }).click();
  expect((await patchResponse).ok()).toBe(true);
  await expect(statusDialog).toBeHidden();

  // =========================================================================
  // 2. Pinyin search in the doc editor `/` menu + 4. List-item drag handles
  // =========================================================================
  const createdDoc = await apiWrite<{ id: string }>(page, "POST", ws.id, "/api/docs", {
    title: "UX Gaps Doc",
    content: "Intro paragraph\n\n- Alpha\n- Beta\n- Gamma\n\nChecklist\n\n- [ ] Task one\n- [x] Task two",
  });
  const docUrl = `/${ws.slug}/docs/${createdDoc.id}`;
  await page.goto(docUrl);

  const body = page.getByRole("textbox", { name: t("docContentLabel") });
  await expect(body).toBeVisible();

  // Type `/daima` at end of Intro paragraph's new line -> matches Code block and inserts it.
  await body.getByText("Intro paragraph", { exact: true }).click();
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await page.keyboard.insertText("/bt");
  const slashMenu = page.getByRole("listbox", { name: t("docInsertBlock") });
  await expect(slashMenu.getByRole("option", { name: t("docBlockHeading1"), exact: true })).toBeVisible();
  await expect(slashMenu.getByRole("option", { name: t("docBlockHeading"), exact: true })).toBeVisible();
  await expect(slashMenu.getByRole("option", { name: t("docBlockHeading3"), exact: true })).toBeVisible();

  await page.keyboard.press("Backspace");
  await page.keyboard.press("Backspace");
  await page.keyboard.insertText("daima");
  await expect(slashMenu.getByRole("option", { name: t("docBlockCode"), exact: true })).toBeVisible();
  await slashMenu.getByRole("option", { name: t("docBlockCode"), exact: true }).click();
  await expect(body.locator("pre")).toBeVisible();
  await page.keyboard.insertText("const ok = 1;");
  await expect(body.locator("pre code")).toContainText("const ok = 1;");

  // Hover bullet item "Beta" -> shows BOTH top-level handle and list-item handle.
  const bulletList = body.locator("ul:not([data-type='taskList'])").first();
  await bulletList.locator("> li").nth(1).hover();
  await expect(page.getByRole("button", { name: t("docBlockHandle") })).toBeVisible();
  const itemHandle = page.getByRole("button", { name: t("docListItemHandle") });
  await expect(itemHandle).toBeVisible();

  // Drag Beta above Alpha using its list-item handle -> Beta moves to index 0.
  const firstItemBox = await bulletList.locator("> li").nth(0).boundingBox();
  expect(firstItemBox).toBeTruthy();
  await itemHandle.dragTo(bulletList.locator("> li").nth(0), {
    targetPosition: { x: 20, y: 4 },
  });
  await expect(bulletList.locator("> li").nth(0)).toHaveText("Beta");
  await expect(bulletList.locator("> li").nth(1)).toHaveText("Alpha");
  await expect(bulletList.locator("> li").nth(2)).toHaveText("Gamma");

  // Open list-item menu on Beta -> Bulleted list is marked current; duplicate adds a sibling copy.
  await bulletList.locator("> li").nth(0).hover();
  await page.getByRole("button", { name: t("docListItemHandle") }).click();
  const itemMenu = page.getByRole("menu", { name: t("docListItemMenuLabel") });
  await expect(itemMenu.getByRole("menuitem", { name: t("docBlockBullet"), exact: true })).toHaveAttribute(
    "aria-current",
    "true",
  );
  await itemMenu.getByRole("menuitem", { name: t("docBlockDuplicate"), exact: true }).click();
  await expect(bulletList.locator("> li")).toHaveCount(4);

  // Delete the duplicated second Beta via list-item menu.
  await bulletList.locator("> li").nth(1).hover();
  await page.getByRole("button", { name: t("docListItemHandle") }).click();
  await page
    .getByRole("menu", { name: t("docListItemMenuLabel") })
    .getByRole("menuitem", { name: t("docBlockDelete"), exact: true })
    .click();
  await expect(bulletList.locator("> li")).toHaveCount(3);

  // Hover Task one -> turn into Numbered list via list-item menu.
  const taskList = body.locator("ul[data-type='taskList']");
  await taskList.locator("> li").nth(0).hover();
  await page.getByRole("button", { name: t("docListItemHandle") }).click();
  await page
    .getByRole("menu", { name: t("docListItemMenuLabel") })
    .getByRole("menuitem", { name: t("docBlockOrdered"), exact: true })
    .click();
  await expect(body.locator("ol > li").first()).toHaveText("Task one");
  await expect(taskList.locator("> li")).toHaveCount(1);

  // =========================================================================
  // 3. Long discussion folding in doc comments (+ deep link auto-expand)
  // =========================================================================
  const rootComment = await apiWrite<{ id: string }>(page, "POST", ws.id, `/api/docs/${createdDoc.id}/comments`, {
    body: "Long thread root",
    anchor_quote: "Intro paragraph",
  });
  const replyIds: string[] = [];
  for (let i = 1; i <= 5; i++) {
    const reply = await apiWrite<{ id: string }>(page, "POST", ws.id, `/api/docs/${createdDoc.id}/comments`, {
      body: `Earlier reply #${i}`,
      parent_id: rootComment.id,
    });
    replyIds.push(reply.id);
  }

  await page.reload();
  await page.getByRole("button", { name: t("docTabComments") + " 1", exact: true }).click();
  const inspector = page.getByRole("complementary", { name: t("docInspectorLabel") });
  await expect(inspector.getByText("Long thread root")).toBeVisible();
  await expect(inspector.getByText("Earlier reply #1")).toHaveCount(0);
  await expect(inspector.getByText("Earlier reply #2")).toHaveCount(0);
  await expect(inspector.getByText("Earlier reply #3")).toHaveCount(0);
  await expect(inspector.getByText("Earlier reply #4")).toBeVisible();
  await expect(inspector.getByText("Earlier reply #5")).toBeVisible();

  const expandBtn = inspector.getByRole("button", {
    name: t("docCommentShowEarlierReplies", { count: 3 }),
    exact: true,
  });
  await expect(expandBtn).toBeVisible();
  await expandBtn.click();
  await expect(inspector.getByText("Earlier reply #1")).toBeVisible();
  await expect(inspector.getByText("Earlier reply #2")).toBeVisible();
  await expect(inspector.getByText("Earlier reply #3")).toBeVisible();
  await expect(expandBtn).toHaveCount(0);

  // Deep link to an earlier reply starts the thread expanded immediately.
  await page.goto(`${docUrl}?thread=${replyIds[1]}`);
  const deepInspector = page.getByRole("complementary", { name: t("docInspectorLabel") });
  await expect(deepInspector.getByText("Earlier reply #2")).toBeVisible();
  await expect(deepInspector.getByText("Earlier reply #1")).toBeVisible();
  await expect(
    deepInspector.getByRole("button", { name: t("docCommentShowEarlierReplies", { count: 3 }), exact: true }),
  ).toHaveCount(0);
});
