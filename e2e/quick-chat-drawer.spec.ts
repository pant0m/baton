import { expect, test as base, type Locator, type Page } from "@playwright/test";
import { controlStack } from "./support/control";
import { t } from "../packages/views/i18n";
import { releasePi, withDaemon, type TestDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { observeRealtime } from "./support/realtime";
import { workspace, write } from "./support/work";

type ChatDetail = { active_run: { id: string } | null; messages: { role: string; body: string }[] };
const button = (root: Page | Locator, name: string) => root.getByRole("button", { name, exact: true });
const drawerOf = (page: Page) => page.getByRole("region", { name: t("quickChatTitle"), exact: true });
const launcherOf = (page: Page) => button(page, t("quickChatLauncher"));
const barOf = (page: Page) => page.getByRole("region", { name: t("shellBarLabel"), exact: true });
const tabName = (title: string, status: "quickChatTabReplying" | "quickChatTabUnread") => t("quickChatTabName", { title, status: t(status) });

const test = base.extend<{ stack: { owner: Awaited<ReturnType<typeof workspace>>; daemon: TestDaemon } }>({
  stack: async ({ page, context }, use) => {
    await context.route(url => url.origin !== webUrl, route => route.abort());
    const owner = await workspace(page);
    await withDaemon(page, owner.id, daemon => use({ owner, daemon }));
  },
});

test.describe.configure({ timeout: 90_000 });
test.use({ actionTimeout: 10_000 });

async function created<T>(response: Awaited<ReturnType<typeof write>>): Promise<T> {
  expect(response.status()).toBe(201);
  return response.json() as Promise<T>;
}

function documentNavigations(page: Page) {
  const navigations: string[] = [];
  page.on("request", request => {
    if (request.isNavigationRequest() && request.frame() === page.mainFrame()) navigations.push(request.url());
  });
  return navigations;
}

test("the quick-chat drawer chats live from any page, hands off to the full page, and opens from the squad roster", async ({ page, stack }) => {
  const { owner, daemon } = stack;
  const agent = await created<{ id: string; name: string }>(await write(page, "POST", "/api/agents", owner.id, {
    name: "Drawer reviewer", runtime_id: daemon.runtimeId, instructions: "Review release work.", max_concurrency: 1,
  }));
  const teammate = await created<{ id: string; name: string }>(await write(page, "POST", "/api/agents", owner.id, {
    name: "Drawer teammate", runtime_id: daemon.runtimeId, instructions: "Help with releases.", max_concurrency: 1,
  }));
  const { squad } = await created<{ squad: { id: string } }>(await write(page, "POST", "/api/squads", owner.id, {
    name: "Drawer squad", mode: "leader_dispatch", leader_agent_id: agent.id,
    members: [{ member_type: "agent", member_id: teammate.id, role: "Back up the reviewer" }],
  }));
  const { user } = await (await page.request.get("/api/me")).json() as { user: { name: string } };

  const socket = await observeRealtime(page);
  await page.goto(`/${owner.slug}/issues`);
  await socket.connected();
  const navigations = documentNavigations(page);

  // Wide windows reach the drawer from the bottom bar instead of the floating launcher; Escape and both shortcut flavours.
  const bar = barOf(page);
  const newChat = button(bar, t("quickChatNew"));
  await expect(launcherOf(page)).toBeHidden();
  await expect(newChat).toHaveAttribute("aria-keyshortcuts", "Meta+Shift+J Control+Shift+J");
  await newChat.click();
  const drawer = drawerOf(page);
  await expect(drawer).toBeVisible();
  const [drawerBox, barBox] = [await drawer.boundingBox(), await bar.boundingBox()];
  expect(drawerBox!.y + drawerBox!.height).toBeLessThanOrEqual(barBox!.y);
  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await expect(newChat).toBeFocused();
  await page.keyboard.press("Control+j");
  await expect(drawer).toBeVisible();
  await page.keyboard.press("Control+j");
  await expect(drawer).toBeHidden();
  await page.keyboard.press("Meta+j");
  await expect(drawer).toBeVisible();
  // The new-chat shortcut closes a drawer already on a new chat and reopens it there.
  await page.keyboard.press("Control+Shift+J");
  await expect(drawer).toBeHidden();
  await page.keyboard.press("Control+Shift+J");
  await expect(drawer.getByText(t("quickChatPickerHeading"), { exact: true })).toBeVisible();

  // Start a chat inside the drawer and watch it stream and commit without leaving the issues page.
  const start = button(drawer, t("chatLaunchpadStartWith", { name: agent.name }));
  const card = drawer.getByRole("listitem").filter({ has: button(page, t("chatLaunchpadStartWith", { name: agent.name })) });
  await expect(card.getByText(t("chatExecutorBadge", { machine: daemon.machineName, owner: user.name }), { exact: true })).toBeVisible();
  await expect(card.getByText("pi", { exact: true })).toBeAttached();
  const title = "Drawer release review";
  await drawer.getByLabel(t("chatCreateTitleLabel"), { exact: true }).fill(title);
  await start.click();
  await expect(drawer.getByRole("heading", { name: title, exact: true })).toBeVisible();
  const chats = await (await page.request.get("/api/chats", { headers: { "X-Workspace-ID": owner.id } })).json() as { chats: { id: string; title: string }[] };
  const chatId = chats.chats.find(chat => chat.title === title)!.id;

  const liveReply = "Streaming the first reply in the drawer.";
  await page.route(`**/api/chats/${chatId}/runs/*/events*`, async route => {
    const response = await route.fetch();
    const eventPage = await response.json() as {
      events: { kind: string; payload: { type?: string; delta?: unknown } | null }[];
    };
    for (const { kind, payload } of eventPage.events) {
      if (kind === "message" && payload?.type === "delta" &&
          typeof payload.delta === "string" && payload.delta.startsWith("Streaming the first reply.")) {
        payload.delta = `${liveReply}<baton-fol`;
      }
    }
    await route.fulfill({ response, json: eventPage });
  });

  const editor = drawer.getByLabel(t("chatComposerLabel"), { exact: true });
  await editor.fill("Review context");
  await editor.press("Shift+Enter");
  await expect(editor).toHaveValue("Review context\n");
  await page.keyboard.insertText("Start the private conversation");
  await editor.press("Enter");
  await expect(editor).toHaveValue("");
  // The input is disabled while the message goes out; focus comes back so Escape still closes the drawer.
  await expect(editor).toBeFocused();
  await expect(drawer.getByText(liveReply, { exact: true })).toBeVisible();
  await expect(button(drawer, t("chatStop"))).toBeVisible();
  let runId: string | undefined;
  await expect.poll(async () => {
    const detail = await (await page.request.get(`/api/chats/${chatId}`, { headers: { "X-Workspace-ID": owner.id } })).json() as ChatDetail;
    runId = detail.active_run?.id;
    return runId;
  }).toBeDefined();
  await button(drawer, t("quickChatClose")).click();
  await expect(drawer).toBeHidden();
  // The bar keeps a tab for the chat: replying while the run is live, unread once it finishes, plain after reading.
  await expect(button(bar, tabName(title, "quickChatTabReplying"))).toBeVisible();
  await releasePi(daemon, runId!, "finish");
  await expect(button(bar, tabName(title, "quickChatTabUnread"))).toBeVisible();
  await expect(page.getByRole("link", { name: `${t("navChats")} 1 ${t("chatUnreadCountUnit")}`, exact: true })).toBeVisible();
  await button(bar, tabName(title, "quickChatTabUnread")).click();
  await expect(button(bar, title)).toBeVisible();
  await expect(button(drawer, t("chatStop"))).toBeHidden();
  await expect(drawer.getByRole("article").filter({ hasText: /Streaming the first reply\./u })).toBeVisible();
  await expect(page.getByRole("link", { name: t("navChats"), exact: true })).toBeVisible();
  await expect(page).toHaveURL(`/${owner.slug}/issues`);

  // Hand off to the full chat page with the transcript intact; the launcher stays away from the full composer.
  await drawer.getByRole("link", { name: t("quickChatOpenFull"), exact: true }).click();
  await expect(page).toHaveURL(`/${owner.slug}/chats/${chatId}`);
  await expect(page.getByRole("heading", { name: title, exact: true })).toBeVisible();
  await expect(page.getByRole("article").filter({ hasText: "Start the private conversation" })).toBeVisible();
  await expect(page.getByRole("article").filter({ hasText: /Streaming the first reply\./u })).toBeVisible();
  await expect(drawer).toBeHidden();
  await expect(launcherOf(page)).toBeHidden();
  await expect(bar).toBeVisible();
  await expect(newChat).toHaveCount(0);
  await page.keyboard.press("Meta+j");
  await expect(drawer).toBeHidden();

  // Quote part of the reply into the composer without sending it.
  const reply = page.getByRole("article").filter({ hasText: /Streaming the first reply\./u });
  await reply.getByText(/Streaming the first reply\./u).click({ clickCount: 3 });
  await button(reply, t("chatQuoteSelection")).click();
  const fullComposer = page.getByLabel(t("chatComposerLabel"), { exact: true });
  await expect(fullComposer).toHaveValue(/^> Streaming the first reply\./u);
  await expect(fullComposer).toBeFocused();

  // On the chat pages the new-chat shortcut opens the list's picker beside the open chat instead of the drawer,
  // and Escape hands focus back to the composer.
  await page.keyboard.press("Meta+Shift+J");
  const picker = page.getByRole("dialog", { name: t("chatQuickPickerLabel"), exact: true });
  await expect(picker).toBeVisible();
  await expect(drawer).toBeHidden();
  await expect(page).toHaveURL(`/${owner.slug}/chats/${chatId}`);
  await page.keyboard.press("Escape");
  await expect(picker).toBeHidden();
  await expect(fullComposer).toBeFocused();
  await expect(page).toHaveURL(`/${owner.slug}/chats/${chatId}`);

  // The squad roster opens the drawer with that agent suggested first.
  await page.goto(`/${owner.slug}/squads/${squad.id}`);
  await expect(page.getByRole("heading", { name: "Drawer squad", exact: true, level: 1 })).toBeVisible();
  await button(page, t("quickChatWithNamedAgent", { name: teammate.name })).click();
  await expect(drawer).toBeVisible();
  await expect(drawer.getByText(t("quickChatPickerHeading"), { exact: true })).toBeVisible();
  const suggested = drawer.getByRole("listitem").first();
  await expect(suggested.getByText(teammate.name, { exact: true })).toBeVisible();
  await expect(suggested.getByText(t("quickChatSuggested"), { exact: true })).toBeVisible();
  await expect(button(drawer, t("chatLaunchpadStartWith", { name: agent.name }))).toBeVisible();
  await button(drawer, t("quickChatClose")).click();
  await expect(drawer).toBeHidden();
  expect(navigations.filter(url => !url.endsWith(`/squads/${squad.id}`))).toEqual([]);

  // Narrow windows drop the bar and fall back to the floating launcher.
  await page.setViewportSize({ width: 600, height: 800 });
  await expect(bar).toBeHidden();
  await expect(launcherOf(page)).toHaveAttribute("aria-keyshortcuts", "Meta+J Control+J");
  await launcherOf(page).click();
  await expect(drawer).toBeVisible();
  await expect(launcherOf(page)).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(launcherOf(page)).toBeFocused();
});

test("the bar's chat history starts empty, queued messages for an offline executor say so, and tabs follow other windows and fit narrow bars", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  let runtimeId = "";
  await withDaemon(page, owner.id, async daemon => { runtimeId = daemon.runtimeId; });
  const agent = await created<{ id: string }>(await write(page, "POST", "/api/agents", owner.id, {
    name: "Offline reviewer", runtime_id: runtimeId, instructions: "Review release work.", max_concurrency: 1,
  }));
  await controlStack(`expire-runtime ${owner.id} ${runtimeId}`);
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(`/${owner.slug}/issues`);
  const bar = barOf(page);
  const drawer = drawerOf(page);
  const history = button(bar, t("quickChatHistory"));

  await history.click();
  await expect(page.getByRole("menu", { name: t("quickChatHistory"), exact: true }).getByText(t("quickChatHistoryEmpty"), { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");

  const titles = ["Quarterly release review with a very long title", "Another long conversation about rollbacks", "Third thread", "Fourth thread"];
  for (const title of titles) await created(await write(page, "POST", "/api/chats", owner.id, { agent_id: agent.id, title }));
  await page.reload();
  await history.click();
  await page.getByRole("menuitem", { name: titles[0]! }).click();
  const editor = drawer.getByLabel(t("chatComposerLabel"), { exact: true });
  await editor.fill("Is anyone there?");
  await editor.press("Enter");
  const queue = drawer.getByRole("region", { name: t("chatQueuedCount", { count: 1 }), exact: true });
  await expect(queue.getByText(t("runWaitRuntimeOffline"), { exact: true })).toBeVisible();
  await expect(editor).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await expect(history).toBeFocused();

  // A second window of the same browser shows the tab at once, and a tab closed there leaves here.
  const other = await context.newPage();
  await other.goto(`/${owner.slug}/issues`);
  const otherBar = barOf(other);
  await expect(button(otherBar, titles[0]!)).toBeVisible();
  await history.click();
  await page.getByRole("menuitem", { name: titles[1]! }).click();
  await expect(button(otherBar, titles[1]!)).toBeVisible();
  await page.keyboard.press("Escape");
  await button(otherBar, t("quickChatTabClose", { title: titles[1]! })).click();
  await expect(button(bar, titles[1]!)).toBeHidden();
  await other.close();

  // Open the rest, then narrow the window: tabs shrink, truncate and never paint over the status or the buttons.
  for (const title of titles.slice(2)) {
    await history.click();
    await page.getByRole("menuitem", { name: title }).click();
    await page.keyboard.press("Escape");
  }
  for (const width of [1024, 900, 768]) {
    await page.setViewportSize({ width, height: 800 });
    const group = bar.getByRole("group", { name: t("quickChatTitle"), exact: true });
    await expect(group).toBeVisible();
    await expect(bar.getByRole("link").first()).toBeVisible();
    // Tabs are re-fitted once the bar's new width is measured, so wait for the settled layout.
    await expect.poll(() => bar.evaluate((element, newLabel) => {
      const rect = (node: Element) => node.getBoundingClientRect();
      const statusRight = Math.max(...[...element.querySelectorAll("a")].map(link => rect(link).right));
      const newLeft = rect([...element.querySelectorAll("button")].find(item => item.textContent?.includes(newLabel))!).left;
      const tabs = [...element.querySelectorAll("[role=group] button[aria-expanded]")].map(tab => rect(tab));
      return tabs.length > 0 && tabs.every(tab => tab.left >= statusRight && tab.right <= newLeft);
    }, t("quickChatNew"))).toBe(true);
  }
});
