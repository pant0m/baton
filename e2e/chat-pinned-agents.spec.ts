import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

test("pin chat agents from picker and detail page, reorder with persistence, start chat, show in quick-chat picker, and clean up on archive", async ({ page }) => {
  const owner = await workspace(page);

  const atlasResp = await write(page, "POST", "/api/agents", owner.id, { name: "Atlas" });
  expect(atlasResp.status()).toBe(201);
  const atlas = await atlasResp.json() as { id: string; name: string };

  const beaconResp = await write(page, "POST", "/api/agents", owner.id, { name: "Beacon" });
  expect(beaconResp.status()).toBe(201);
  const beacon = await beaconResp.json() as { id: string; name: string };

  // 1. Pin Atlas from the quick new-chat agent picker on /chats.
  await page.goto(`/${owner.slug}/chats`);
  await page.getByRole("button", { name: t("chatNew"), exact: true }).click();
  const picker = page.getByRole("dialog", { name: t("chatQuickPickerLabel") });
  await expect(picker).toBeVisible();
  const atlasRow = picker.locator("li", { hasText: atlas.name });
  await atlasRow.getByRole("button", { name: t("chatPinAgentTitle"), exact: true }).click();
  await expect(atlasRow.getByRole("button", { name: t("chatUnpinAgentTitle"), exact: true })).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("Escape");

  const bar = page.getByRole("region", { name: t("chatPinnedAgentsLabel"), exact: true });
  await expect(bar).toBeVisible();
  await expect(bar.getByRole("button", { name: t("chatPinnedAgentStart", { name: atlas.name }), exact: true })).toBeVisible();

  // 2. Pin Beacon from its agent detail page.
  await page.goto(`/${owner.slug}/agents/${beacon.id}`);
  const detailPin = page.getByRole("button", { name: t("chatPinAgentTitle"), exact: true });
  await expect(detailPin).toHaveAttribute("aria-pressed", "false");
  await detailPin.click();
  await expect(page.getByRole("button", { name: t("chatUnpinAgentTitle"), exact: true })).toHaveAttribute("aria-pressed", "true");

  // 3. Back on /chats, verify order [Atlas, Beacon], reorder by keyboard, and verify persistence across reload.
  await page.goto(`/${owner.slug}/chats`);
  await expect(bar.getByRole("button")).toHaveCount(2);
  await expect(bar.getByRole("button").nth(0)).toHaveAccessibleName(t("chatPinnedAgentStart", { name: atlas.name }));
  await expect(bar.getByRole("button").nth(1)).toHaveAccessibleName(t("chatPinnedAgentStart", { name: beacon.name }));

  const atlasBarButton = bar.getByRole("button", { name: t("chatPinnedAgentStart", { name: atlas.name }), exact: true });
  await atlasBarButton.focus();
  const saved = page.waitForResponse(response =>
    response.request().method() === "PUT" && new URL(response.url()).pathname.endsWith("/pinned-agents/order"));
  await page.keyboard.press("Shift+ArrowRight");
  expect((await saved).ok()).toBe(true);
  await expect(bar.getByRole("button").nth(0)).toHaveAccessibleName(t("chatPinnedAgentStart", { name: beacon.name }));
  await expect(bar.getByRole("button").nth(1)).toHaveAccessibleName(t("chatPinnedAgentStart", { name: atlas.name }));

  await page.reload();
  await expect(bar.getByRole("button").nth(0)).toHaveAccessibleName(t("chatPinnedAgentStart", { name: beacon.name }));
  await expect(bar.getByRole("button").nth(1)).toHaveAccessibleName(t("chatPinnedAgentStart", { name: atlas.name }));

  // 4. Clicking a pinned avatar starts a new chat with that agent.
  await bar.getByRole("button", { name: t("chatPinnedAgentStart", { name: beacon.name }), exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/${owner.slug}/chats/[0-9a-f-]+$`));

  // 5. Quick-Chat drawer (picker view) shows the pinned agents bar and starts a chat inside the drawer.
  await page.goto(`/${owner.slug}/issues`);
  await page.getByRole("region", { name: t("shellBarLabel") }).getByRole("button", { name: t("quickChatNew"), exact: true }).click();
  const drawer = page.getByRole("region", { name: t("quickChatTitle"), exact: true });
  const drawerBar = drawer.getByRole("region", { name: t("chatPinnedAgentsLabel"), exact: true });
  await expect(drawerBar).toBeVisible();
  await drawerBar.getByRole("button", { name: t("chatPinnedAgentStart", { name: atlas.name }), exact: true }).click();
  await expect(drawer.getByRole("link", { name: t("quickChatOpenFull"), exact: true })).toBeVisible();
  await expect(drawerBar).toHaveCount(0);

  // 6. Archiving Beacon automatically removes its pin on the chats page via realtime & server cleanup.
  await page.goto(`/${owner.slug}/chats`);
  await expect(bar.getByRole("button")).toHaveCount(2);
  const archiveResp = await write(page, "POST", `/api/agents/${beacon.id}/archive`, owner.id, {});
  expect(archiveResp.status()).toBe(200);
  await expect(bar.getByRole("button")).toHaveCount(1);
  await expect(bar.getByRole("button").nth(0)).toHaveAccessibleName(t("chatPinnedAgentStart", { name: atlas.name }));

  // 7. Unpinning Atlas removes the bar cleanly.
  await page.getByRole("button", { name: t("chatNew"), exact: true }).click();
  const atlasPickerRow = picker.locator("li", { hasText: atlas.name });
  await atlasPickerRow.getByRole("button", { name: t("chatUnpinAgentTitle"), exact: true }).click();
  await expect(bar).toHaveCount(0);
});
