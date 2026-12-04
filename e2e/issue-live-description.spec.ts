import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { controlStack } from "./support/control";
import { joinAsMember } from "./support/member";
import { workspace, write } from "./support/work";

test.beforeAll(() => controlStack("enable-live"));
test.afterAll(() => controlStack("disable-live"));

const description = (page: Page) =>
  page.getByRole("textbox", { name: t("issueDescription") });

// Remote cursors render their owner's name inside the editor.
const text = (page: Page) =>
  description(page).evaluate((root) => {
    const copy = root.cloneNode(true) as HTMLElement;
    copy.querySelectorAll(".ProseMirror-yjs-cursor").forEach((cursor) => cursor.remove());
    return copy.textContent;
  });

async function append(page: Page, paragraph: number, text: string) {
  const target = description(page).locator(":scope > p").nth(paragraph);
  await target.click();
  await target.evaluate((p) => {
    type Bound = {
      view: { posAtDOM(node: Node, offset: number): number; focus(): void };
      commands: { setTextSelection(position: number): boolean };
    };
    const { editor } = p.parentElement as HTMLElement & { editor: Bound };
    editor.commands.setTextSelection(
      editor.view.posAtDOM(p, p.childNodes.length),
    );
    editor.view.focus();
  });
  await page.keyboard.insertText(text);
}

test("two members co-edit an issue description and an agent-style API edit merges in", async ({
  page,
  browser,
  baseURL,
}) => {
  const ws = await workspace(page);
  const context = await browser.newContext({ baseURL });
  try {
    const peer = await context.newPage();
    const member = await joinAsMember(peer, ws);
    const created = await write(page, "POST", "/api/issues", ws.id, {
      title: "Shared spec",
      description: "First\n\nSecond",
    });
    const issue = await created.json();
    const route = "/" + ws.slug + "/issues/" + issue.id;
    await Promise.all([page.goto(route), peer.goto(route)]);
    for (const p of [page, peer])
      await expect(description(p)).toHaveAttribute("contenteditable", "true");

    const me = (await (await page.request.get("/api/me")).json()).user;
    await expect(
      page.getByRole("group", {
        name: t("issueLiveViewers", { names: member.name }),
      }),
    ).toBeVisible();
    await expect(
      peer.getByRole("group", { name: t("issueLiveViewers", { names: me.name }) }),
    ).toBeVisible();

    await append(page, 0, " from owner");
    await append(peer, 1, " from member");
    for (const p of [page, peer])
      await expect.poll(() => text(p)).toBe("First from ownerSecond from member");

    const read = async () =>
      (
        await page.request.get("/api/issues/" + issue.id, {
          headers: { "X-Workspace-ID": ws.id },
        })
      ).json();
    await expect
      .poll(async () => (await read()).description)
      .toBe("First from owner\n\nSecond from member");

    // A title save stays valid while the description keeps changing.
    const titled = await write(page, "PATCH", "/api/issues/" + issue.id, ws.id, {
      title: "Shared spec v2",
      title_revision: issue.title_revision,
    });
    expect(titled.ok()).toBe(true);

    const edited = await write(
      page,
      "PATCH",
      "/api/issues/" + issue.id + "/description",
      ws.id,
      { old_text: "Second from member", new_text: "Second, edited by API" },
    );
    expect(edited.ok()).toBe(true);
    for (const p of [page, peer])
      await expect.poll(() => text(p)).toBe("First from ownerSecond, edited by API");
  } finally {
    await context.close();
  }
});
