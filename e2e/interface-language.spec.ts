import { expect, test } from "@playwright/test";
import { openSettings } from "./support/settings";
import { workspace, write } from "./support/work";
import { webUrl } from "./support/ports";

test("switches the mounted interface to English and keeps the account language after reload", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const settings = await openSettings(page, "settingsProfile");
  const language = settings.getByRole("combobox", { name: "界面语言" });
  await expect(language).toHaveValue("zh-CN");
  const loads = await page.evaluate(() => performance.timeOrigin);
  await language.selectOption("en");
  const englishSettings = page.getByRole("dialog", { name: "Settings", exact: true });
  await expect(englishSettings.getByRole("heading", { name: "Profile", exact: true })).toBeVisible();
  await expect(englishSettings.getByRole("combobox", { name: "Interface language" })).toHaveValue("en");
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  expect(await page.evaluate(() => performance.timeOrigin)).toBe(loads);
  await englishSettings.getByRole("button", { name: "Close settings", exact: true }).click();

  const nav = page.getByRole("navigation", { name: "Workspace navigation", exact: true });
  await expect(nav.getByRole("link", { name: "Issues", exact: true })).toBeVisible();
  await expect(page).toHaveTitle("Issues | Baton");
  await expect(page.getByRole("region", { name: "Backlog", exact: true })).toBeVisible();
  await expect(page.getByRole("main").getByRole("button", { name: "New issue", exact: true })).toBeVisible();

  const agent = await write(page, "POST", "/api/agents", owner.id, { name: "Test agent" });
  expect(agent.status()).toBe(201);
  const { id } = await agent.json() as { id: string };
  const chat = await write(page, "POST", "/api/chats", owner.id, { agent_id: id, title: "Language test chat" });
  expect(chat.status()).toBe(201);
  const { chat: { id: chatId } } = await chat.json() as { chat: { id: string } };
  await nav.getByRole("link", { name: "Chats", exact: true }).click();
  await page.getByText("Language test chat", { exact: true }).click();
  await expect(page).toHaveURL(`/${owner.slug}/chats/${chatId}`);
  await expect(page.getByRole("textbox", { name: "Message", exact: true })).toBeVisible();
  await expect(page).toHaveTitle("Chats | Baton");

  await page.reload();
  await expect(page.getByRole("textbox", { name: "Message", exact: true })).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  const me = await page.request.get("/api/me");
  expect((await me.json()).user.interface_language).toBe("en");

  // The account menu at the bottom of the sidebar changes the same account preference.
  const accountMenu = () => page.getByRole("button", { name: /^(Account menu for |.+的账号菜单$)/u });
  const chooseLanguage = async (menuItem: string, choice: string) => {
    await accountMenu().click();
    await page.getByRole("menuitem", { name: menuItem, exact: true }).click();
    await page.getByRole("menuitemradio", { name: choice }).click();
    await expect(page.getByRole("menu")).toHaveCount(0);
  };
  await chooseLanguage("Interface language", "Simplified Chinese");
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
  await expect(page.getByRole("complementary").getByRole("link", { name: "任务", exact: true })).toBeVisible();
  await expect(accountMenu()).toBeFocused();
  await chooseLanguage("界面语言", "English");
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(page.getByRole("complementary").getByRole("link", { name: "Issues", exact: true })).toBeVisible();
  expect((await (await page.request.get("/api/me")).json()).user.interface_language).toBe("en");
});
