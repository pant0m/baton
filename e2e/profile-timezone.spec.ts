import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { openSettings } from "./support/settings";
import { workspace, write } from "./support/work";

test.use({ timezoneId: "America/Los_Angeles" });

test("profile timezone prefills from browser without auto-saving, persists selection, steers digest starter, and clears to null", async ({ page }) => {
  const owner = await workspace(page);

  const initialMe = await page.request.get("/api/me");
  expect(initialMe.status()).toBe(200);
  expect((await initialMe.json()).user.timezone).toBeNull();

  const settings = await openSettings(page, "settingsProfile");
  const tzInput = settings.getByRole("combobox", { name: t("profileTimezone"), exact: true });
  await expect(tzInput).toHaveValue("America/Los_Angeles");

  // Prefilling must not save automatically.
  const beforeSave = await page.request.get("/api/me");
  expect((await beforeSave.json()).user.timezone).toBeNull();

  // Search for Asia/Shanghai, select it, and save.
  await tzInput.fill("Shanghai");
  const list = settings.getByRole("listbox", { name: t("profileTimezoneList"), exact: true });
  await list.getByRole("option", { name: "Asia/Shanghai", exact: true }).click();
  await expect(tzInput).toHaveValue("Asia/Shanghai");

  const savedPatch = page.waitForResponse(res => new URL(res.url()).pathname === "/api/me" && res.request().method() === "PATCH");
  await settings.getByRole("button", { name: t("profileTimezoneSave"), exact: true }).click();
  expect((await savedPatch).status()).toBe(200);

  const afterSave = await page.request.get("/api/me");
  expect((await afterSave.json()).user.timezone).toBe("Asia/Shanghai");

  // Reload and confirm the saved timezone persists.
  await page.goto(`/${owner.slug}/settings/profile`);
  const reloadedInput = page.getByRole("combobox", { name: t("profileTimezone"), exact: true });
  await expect(reloadedInput).toHaveValue("Asia/Shanghai");
  await expect(page.getByRole("button", { name: t("profileTimezoneSave"), exact: true })).toBeDisabled();

  // Chief of Staff daily digest starter prefers saved Asia/Shanghai over browser America/Los_Angeles.
  await withDaemon(page, owner.id, async () => {
    const agentsResp = await page.request.get("/api/agents", { headers: { "X-Workspace-ID": owner.id } });
    expect(agentsResp.status()).toBe(200);
    const { agents } = await agentsResp.json() as { agents: { id: string; is_chief_of_staff?: boolean }[] };
    const chief = agents.find(item => item.is_chief_of_staff);
    if (!chief) throw new Error("Chief of Staff agent not found");

    const chatResp = await write(page, "POST", "/api/chats", owner.id, { agent_id: chief.id });
    expect(chatResp.status()).toBe(201);
    const { chat } = await chatResp.json() as { chat: { id: string } };
    await page.goto(`/${owner.slug}/chats/${chat.id}`);

    const starters = page.getByRole("group");
    await starters.getByRole("button", { name: new RegExp(t("chatChiefStarterDigestTitle"), "u") }).click();
    const composer = page.getByLabel(t("chatComposerLabel"), { exact: true });
    await expect(composer).toHaveValue(/Asia\/Shanghai/u);
    await expect(composer).not.toHaveValue(/America\/Los_Angeles/u);
  });

  // Clear timezone back to unset and save.
  await page.goto(`/${owner.slug}/settings/profile`);
  const clearInput = page.getByRole("combobox", { name: t("profileTimezone"), exact: true });
  await expect(clearInput).toHaveValue("Asia/Shanghai");
  await page.getByRole("button", { name: t("profileTimezoneClear"), exact: true }).click();
  await expect(clearInput).toHaveValue("");

  const clearedPatch = page.waitForResponse(res => new URL(res.url()).pathname === "/api/me" && res.request().method() === "PATCH");
  await page.getByRole("button", { name: t("profileTimezoneSave"), exact: true }).click();
  expect((await clearedPatch).status()).toBe(200);
  await expect(clearInput).toHaveValue("");

  const afterClear = await page.request.get("/api/me");
  expect((await afterClear.json()).user.timezone).toBeNull();
});
