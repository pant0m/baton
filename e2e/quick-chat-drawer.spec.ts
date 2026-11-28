import { expect, test as base, type Locator, type Page } from "@playwright/test";
import { format } from "../packages/views/i18n";
import { tChats } from "../packages/views/i18n/zh-chats";
import { releasePi, withDaemon, type TestDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { observeRealtime } from "./support/realtime";
import { workspace, write } from "./support/work";

type ChatDetail = { active_run: { id: string } | null; messages: { role: string; body: string }[] };
const button = (root: Page | Locator, name: string) => root.getByRole("button", { name, exact: true });
const drawerOf = (page: Page) => page.getByRole("region", { name: tChats("quickChatTitle"), exact: true });
const launcherOf = (page: Page) => button(page, tChats("quickChatLauncher"));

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

  // Launcher, Escape and both shortcut flavours.
  await expect(launcherOf(page)).toHaveAttribute("aria-keyshortcuts", "Meta+J Control+J");
  await launcherOf(page).click();
  const drawer = drawerOf(page);
  await expect(drawer).toBeVisible();
  await expect(launcherOf(page)).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await expect(launcherOf(page)).toBeFocused();
  await page.keyboard.press("Control+j");
  await expect(drawer).toBeVisible();
  await page.keyboard.press("Control+j");
  await expect(drawer).toBeHidden();
  await page.keyboard.press("Meta+j");
  await expect(drawer).toBeVisible();

  // Start a chat inside the drawer and watch it stream and commit without leaving the issues page.
  const start = button(drawer, format(tChats("chatLaunchpadStartWith"), { name: agent.name }));
  const card = drawer.getByRole("listitem").filter({ has: button(page, format(tChats("chatLaunchpadStartWith"), { name: agent.name })) });
  await expect(card.getByText(format(tChats("chatExecutorBadge"), { machine: daemon.machineName, owner: user.name }), { exact: true })).toBeVisible();
  await expect(card.getByText("pi", { exact: true })).toBeAttached();
  const title = "Drawer release review";
  await drawer.getByLabel(tChats("chatCreateTitleLabel"), { exact: true }).fill(title);
  await start.click();
  await expect(drawer.getByRole("heading", { name: title, exact: true })).toBeVisible();
  const chats = await (await page.request.get("/api/chats", { headers: { "X-Workspace-ID": owner.id } })).json() as { chats: { id: string; title: string }[] };
  const chatId = chats.chats.find(chat => chat.title === title)!.id;

  const editor = drawer.getByLabel(tChats("chatComposerLabel"), { exact: true });
  await editor.fill("Start the private conversation");
  await button(drawer, tChats("chatSend")).click();
  await expect(editor).toHaveValue("");
  await expect(drawer.getByText(/^Streaming the first reply\./u)).toBeVisible();
  await expect(button(drawer, tChats("chatStop"))).toBeVisible();
  let runId: string | undefined;
  await expect.poll(async () => {
    const detail = await (await page.request.get(`/api/chats/${chatId}`, { headers: { "X-Workspace-ID": owner.id } })).json() as ChatDetail;
    runId = detail.active_run?.id;
    return runId;
  }).toBeDefined();
  await releasePi(daemon, runId!, "finish");
  await expect(button(drawer, tChats("chatStop"))).toBeHidden();
  await expect(drawer.getByRole("article").filter({ hasText: /Streaming the first reply\./u })).toBeVisible();
  await expect(page).toHaveURL(`/${owner.slug}/issues`);

  // Hand off to the full chat page with the transcript intact; the launcher stays away from the full composer.
  await drawer.getByRole("link", { name: tChats("quickChatOpenFull"), exact: true }).click();
  await expect(page).toHaveURL(`/${owner.slug}/chats/${chatId}`);
  await expect(page.getByRole("heading", { name: title, exact: true })).toBeVisible();
  await expect(page.getByRole("article").filter({ hasText: "Start the private conversation" })).toBeVisible();
  await expect(page.getByRole("article").filter({ hasText: /Streaming the first reply\./u })).toBeVisible();
  await expect(drawer).toBeHidden();
  await expect(launcherOf(page)).toBeHidden();
  await page.keyboard.press("Meta+j");
  await expect(drawer).toBeHidden();

  // The squad roster opens the drawer with that agent suggested first.
  await page.goto(`/${owner.slug}/squads/${squad.id}`);
  await expect(page.getByRole("heading", { name: "Drawer squad", exact: true, level: 1 })).toBeVisible();
  await button(page, format(tChats("quickChatWithNamedAgent"), { name: teammate.name })).click();
  await expect(drawer).toBeVisible();
  await expect(drawer.getByText(tChats("quickChatPickerHeading"), { exact: true })).toBeVisible();
  const suggested = drawer.getByRole("listitem").first();
  await expect(suggested.getByText(teammate.name, { exact: true })).toBeVisible();
  await expect(suggested.getByText(tChats("quickChatSuggested"), { exact: true })).toBeVisible();
  await expect(button(drawer, format(tChats("chatLaunchpadStartWith"), { name: agent.name }))).toBeVisible();
  await button(drawer, tChats("quickChatClose")).click();
  await expect(drawer).toBeHidden();
  expect(navigations.filter(url => !url.endsWith(`/squads/${squad.id}`))).toEqual([]);
});
