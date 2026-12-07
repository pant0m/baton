import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { releasePi, withDaemon } from "./support/daemon";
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
  // Blocks get room between them and a heading reads as one.
  const rhythm = await reply.evaluate(article => {
    const style = (selector: string) => getComputedStyle(article.querySelector(selector)!);
    const gap = (above: string, below: string) =>
      article.querySelector(below)!.getBoundingClientRect().top - article.querySelector(above)!.getBoundingClientRect().bottom;
    return {
      headingLarger: parseFloat(style("h4").fontSize) > parseFloat(style("p").fontSize),
      paragraphToList: gap("p", "ol") >= 8,
      listToCode: gap("ol", "pre") >= 8,
    };
  });
  expect(rhythm).toEqual({ headingLarger: true, paragraphToList: true, listToCode: true });

  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(`/${slug}/issues`);
  const bar = page.getByRole("region", { name: t("shellBarLabel"), exact: true });
  await bar.getByRole("button", { name: t("quickChatHistory"), exact: true }).click();
  await page.getByRole("menuitem", { name: title }).click();
  const drawer = page.getByRole("region", { name: t("quickChatTitle"), exact: true });
  const drawerColumn = drawer.getByRole("region", { name: t("chatMessagesLabel"), exact: true });
  await expectReplyFits(drawerColumn, drawerColumn.getByRole("article").filter({ hasText: "Findings" }));
  // The messages keep at least half of the window (to the pixel), also with a long draft.
  const messagesShare = () => drawerColumn.evaluate(column => (column.parentElement!.getBoundingClientRect().height + 1)
    / column.closest("section[aria-labelledby]")!.getBoundingClientRect().height);
  expect(await messagesShare()).toBeGreaterThanOrEqual(0.5);
  await drawer.getByLabel(t("chatComposerLabel"), { exact: true })
    .fill(Array.from({ length: 30 }, (_, index) => `Line ${index + 1}`).join("\n"));
  expect(await messagesShare()).toBeGreaterThanOrEqual(0.5);
  await expect(drawer.getByRole("button", { name: t("chatSend"), exact: true })).toBeInViewport();
});

test("messages, queued messages and the composer share one reading column that widens to 56rem", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  await withDaemon(page, owner.id, async daemon => {
    const agent = await (await write(page, "POST", "/api/agents", owner.id, {
      name: "Column reviewer", runtime_id: daemon.runtimeId, instructions: "Explain findings.", max_concurrency: 1,
    })).json() as { id: string };
    const { chat } = await (await write(page, "POST", "/api/chats", owner.id, { agent_id: agent.id, title: "Column" })).json() as { chat: { id: string } };
    // The first reply holds until it is released, so the second message waits in the queue.
    expect((await write(page, "POST", `/api/chats/${chat.id}/messages`, owner.id, { body: "Start the private conversation" })).ok()).toBeTruthy();
    expect((await write(page, "POST", `/api/chats/${chat.id}/messages`, owner.id, { body: "Show a wide reply", busy_action: "queue" })).ok()).toBeTruthy();

    const content = (element: Element) => {
      const rect = element.getBoundingClientRect();
      const style = getComputedStyle(element);
      return { left: Math.round(rect.left + parseFloat(style.paddingLeft)), right: Math.round(rect.right - parseFloat(style.paddingRight)) };
    };
    for (const width of [1920, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`/${owner.slug}/chats/${chat.id}`);
      const queue = page.getByRole("region", { name: t("chatQueuedCount", { count: 1 }), exact: true });
      await expect(queue).toBeVisible();
      const messages = await page.getByRole("region", { name: t("chatMessagesLabel"), exact: true }).evaluate(content);
      const queued = await queue.getByRole("list").evaluate(element => element.getBoundingClientRect())
        .then(rect => ({ left: Math.round(rect.left), right: Math.round(rect.right) }));
      const composer = await page.locator("form").filter({ has: page.getByLabel(t("chatComposerLabel"), { exact: true }) })
        .evaluate(element => element.getBoundingClientRect()).then(rect => ({ left: Math.round(rect.left), right: Math.round(rect.right) }));
      expect(queued).toEqual(messages);
      expect(composer).toEqual(messages);
      // Wide windows cap the text at 56rem; narrower ones fill the pane.
      if (width === 1920) expect(messages.right - messages.left).toBe(56 * 16);
      else expect(messages.right - messages.left).toBeGreaterThan(48 * 16);
    }
  });
});

test("a live reply streams in its final form above one status line that the reply's meta line replaces in place", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  await withDaemon(page, owner.id, async daemon => {
    const agent = await (await write(page, "POST", "/api/agents", owner.id, {
      name: "Live reviewer", runtime_id: daemon.runtimeId, instructions: "Explain findings.", max_concurrency: 1,
    })).json() as { id: string };
    const { chat } = await (await write(page, "POST", "/api/chats", owner.id, { agent_id: agent.id, title: "Live" })).json() as { chat: { id: string } };
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`/${owner.slug}/chats/${chat.id}`);
    expect((await write(page, "POST", `/api/chats/${chat.id}/messages`, owner.id, { body: "Think, use a tool, then reply" })).ok()).toBeTruthy();
    let runId = "";
    await expect.poll(async () => {
      const detail = await (await page.request.get(`/api/chats/${chat.id}`, { headers: { "X-Workspace-ID": owner.id } })).json() as ChatDetail;
      runId = (detail.active_run as { id: string } | null)?.id ?? "";
      return runId;
    }).not.toBe("");

    const column = page.getByRole("region", { name: t("chatMessagesLabel"), exact: true });
    // Copy buttons hold their own empty status for the copied notice.
    const status = column.getByRole("status").filter({ hasText: /\S/u });
    await expect(column.getByText(t("chatStreamThinking"), { exact: true })).toBeVisible();
    await expect(status).toHaveText(t("chatStreamClaimed"));
    await releasePi(daemon, runId, "stream");
    await expect(status).toHaveText(t("chatStreamProcessing", { name: "read" }));
    await releasePi(daemon, runId, "tool");
    await expect(status).toHaveText(t("chatStreamRunning"));

    const text = column.getByText(/^The chat components live/u);
    await expect(text).toBeVisible();
    // The text keeps its place across the row, its type and the gap to the line below it.
    const measure = async (line: Locator) => text.evaluate((paragraph, lineNode) => {
      const box = paragraph.getBoundingClientRect();
      const style = getComputedStyle(paragraph);
      return {
        left: box.left, width: box.width, fontSize: style.fontSize, lineHeight: style.lineHeight,
        gapToLine: Math.round(lineNode!.getBoundingClientRect().top - box.bottom),
      };
    }, await line.elementHandle());
    const live = await measure(status.locator(".."));
    await releasePi(daemon, runId, "finish");
    await expect(status).toBeHidden();
    const reply = column.getByRole("article").filter({ hasText: "Tell me which one to open next." });
    await expect(reply).toBeVisible();
    expect(await measure(reply.locator("time").locator(".."))).toEqual(live);
  });
});
