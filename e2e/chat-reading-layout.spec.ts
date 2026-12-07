import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { workspace, write } from "./support/work";

test.describe.configure({ timeout: 90_000 });

type ChatDetail = { active_run: unknown; messages: { role: string; status: string }[] };

// jsdom has no layout, so only a real browser can tell whether a reply fits its column.
async function expectReplyFits(column: Locator, reply: Locator) {
  await expect(reply).toBeVisible();
  const state = await column.evaluate((node, article) => {
    const bounds = node.getBoundingClientRect();
    const outside = (element: Element) => {
      const rect = element.getBoundingClientRect();
      return rect.left < bounds.left - 0.5 || rect.right > bounds.right + 0.5;
    };
    const scrolls = (element: Element | null) => element !== null && element.scrollWidth > element.clientWidth;
    const blocks = [...article!.querySelectorAll("h4, p, li, blockquote, pre, table")];
    return {
      columnOverflows: node.scrollWidth > node.clientWidth,
      columnInViewport: bounds.left >= 0 && bounds.right <= document.documentElement.clientWidth,
      blocksOutside: blocks.filter(element => element.tagName !== "TABLE" && outside(element)).map(element => element.tagName),
      codeScrolls: scrolls(article!.querySelector("pre")),
      // A table either fits or scrolls inside its own frame.
      tableFrameOutside: outside(article!.querySelector("table")!.parentElement!),
    };
  }, await reply.elementHandle());
  expect(state).toEqual({ columnOverflows: false, columnInViewport: true, blocksOutside: [], codeScrolls: true, tableFrameOutside: false });
}

async function chatWithWideReply(page: Page) {
  const owner = await workspace(page);
  let result: { slug: string; title: string; chatId: string } | undefined;
  await withDaemon(page, owner.id, async daemon => {
    const agentResponse = await write(page, "POST", "/api/agents", owner.id, {
      name: "Layout reviewer", runtime_id: daemon.runtimeId, instructions: "Explain findings.", max_concurrency: 1,
    });
    expect(agentResponse.status()).toBe(201);
    const agent = await agentResponse.json() as { id: string };
    const title = "Duplicate rows";
    const created = await write(page, "POST", "/api/chats", owner.id, { agent_id: agent.id, title });
    expect(created.status()).toBe(201);
    const { chat } = await created.json() as { chat: { id: string } };
    expect((await write(page, "POST", `/api/chats/${chat.id}/messages`, owner.id, { body: "Show a wide reply" })).ok()).toBeTruthy();
    await expect.poll(async () => {
      const detail = await (await page.request.get(`/api/chats/${chat.id}`, { headers: { "X-Workspace-ID": owner.id } })).json() as ChatDetail;
      return detail.messages.some(message => message.role === "assistant" && message.status === "committed");
    }, { timeout: 30_000 }).toBe(true);
    result = { slug: owner.slug, title, chatId: chat.id };
  });
  return result!;
}

test("a reply with wide blocks stays inside its column on a phone and in the quick chat window", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const { slug, title, chatId } = await chatWithWideReply(page);

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`/${slug}/chats/${chatId}`);
  const column = page.getByRole("region", { name: t("chatMessagesLabel"), exact: true });
  const reply = column.getByRole("article").filter({ hasText: "Findings" });
  await expectReplyFits(column, reply);

  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(`/${slug}/issues`);
  const bar = page.getByRole("region", { name: t("shellBarLabel"), exact: true });
  await bar.getByRole("button", { name: t("quickChatHistory"), exact: true }).click();
  await page.getByRole("menuitem", { name: title }).click();
  const drawer = page.getByRole("region", { name: t("quickChatTitle"), exact: true });
  const drawerColumn = drawer.getByRole("region", { name: t("chatMessagesLabel"), exact: true });
  await expectReplyFits(drawerColumn, drawerColumn.getByRole("article").filter({ hasText: "Findings" }));
});
