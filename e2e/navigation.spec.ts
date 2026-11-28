import { expect, test, type Locator, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { formatSquads, tSquads } from "../packages/views/i18n/zh-squads";
import { webUrl } from "./support/ports";
import { workspace, write } from "./support/work";

const link = (root: Page | Locator, name: string) => root.getByRole("link", { name, exact: true });
const button = (root: Page | Locator, name: string) => root.getByRole("button", { name, exact: true });
const sidebar = (page: Page) => page.getByRole("navigation", { name: t("workspaceNav"), exact: true });

async function created<T>(response: Awaited<ReturnType<typeof write>>): Promise<T> {
  expect(response.status()).toBe(201);
  return response.json() as Promise<T>;
}

test("the workforce tabs switch between agents and squads and the squad roster edits in a dialog", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const lead = await created<{ id: string }>(await write(page, "POST", "/api/agents", owner.id, { name: "Squad lead", max_concurrency: 1 }));
  const reviewer = await created<{ id: string }>(await write(page, "POST", "/api/agents", owner.id, { name: "Squad reviewer", max_concurrency: 1 }));
  await created(await write(page, "POST", "/api/squads", owner.id, {
    name: "Release squad", mode: "leader_dispatch", leader_agent_id: lead.id,
    members: [{ member_type: "agent", member_id: reviewer.id, role: "Check the artifact" }],
  }));

  await link(sidebar(page), t("navWorkforce")).click();
  await expect(page).toHaveURL(`/${owner.slug}/agents`);
  await expect(page.getByRole("heading", { name: t("navWorkforce"), level: 1 })).toBeVisible();
  const tabs = page.getByRole("navigation", { name: t("workforceNav"), exact: true });
  await expect(link(tabs, t("agents"))).toHaveAttribute("aria-current", "page");
  await expect(link(page, "Squad lead")).toBeVisible();
  await expect(link(page, "Squad reviewer")).toBeVisible();

  await link(tabs, tSquads("navSquads")).click();
  await expect(page).toHaveURL(`/${owner.slug}/squads`);
  await expect(link(tabs, tSquads("navSquads"))).toHaveAttribute("aria-current", "page");
  await expect(link(tabs, t("agents"))).not.toHaveAttribute("aria-current", "page");
  // Both tabs live under one sidebar entry.
  await expect(link(sidebar(page), t("navWorkforce"))).toHaveAttribute("aria-current", "page");

  await link(page, "Release squad").click();
  await expect(page.getByRole("heading", { name: "Release squad", exact: true, level: 1 })).toBeVisible();
  // The page section also wraps the mode diagram, so take the innermost section that owns the roster heading.
  const roster = page.locator("section").filter({ has: page.getByRole("heading", { name: tSquads("squadRosterHeading"), exact: true }) }).last();
  await expect(roster.getByText(tSquads("squadLeadSection"), { exact: true })).toBeVisible();
  await expect(roster.getByText(tSquads("squadTeammatesSection"), { exact: true })).toBeVisible();
  await expect(link(roster, "Squad lead")).toBeVisible();
  await expect(roster.getByText(tSquads("squadLeaderBadge"), { exact: true })).toBeVisible();
  await expect(link(roster, "Squad reviewer")).toBeVisible();
  await expect(roster.getByText("Check the artifact", { exact: true })).toBeVisible();

  await button(page, tSquads("squadEdit")).click();
  const form = page.getByRole("dialog", { name: tSquads("squadEdit"), exact: true });
  await form.getByLabel(tSquads("squadDescription"), { exact: true }).fill("Ships every release");
  await form.getByLabel(formatSquads("squadMemberRoleNamed", { name: "Squad reviewer" }), { exact: true }).fill("Verify the build");
  const saved = page.waitForResponse(response => /^\/api\/squads\/[\w-]+$/u.test(new URL(response.url()).pathname) &&
    response.request().method() === "PATCH");
  await button(form, t("save")).click();
  expect((await saved).status()).toBe(200);
  await expect(form).toBeHidden();
  await expect(page.getByRole("status").filter({ hasText: t("saved") })).toBeVisible();
  await expect(page.getByText("Ships every release", { exact: true })).toBeVisible();
  await expect(roster.getByText("Verify the build", { exact: true })).toBeVisible();
  await expect(roster.getByText("Check the artifact", { exact: true })).toBeHidden();
});

test("the settings hub opens on statuses and switches between its sections", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await link(sidebar(page), t("settings")).click();
  await expect(page).toHaveURL(`/${owner.slug}/settings/statuses`);
  const sections = page.getByRole("navigation", { name: t("settingsNav"), exact: true });
  await expect(page.getByRole("heading", { name: t("statuses"), level: 1 })).toBeVisible();
  await expect(link(sections, t("statuses"))).toHaveAttribute("aria-current", "page");

  for (const [key, path] of [
    ["settingsGeneral", "general"], ["labels", "labels"], ["workflows", "workflows"], ["mcpSettings", "mcp"],
    ["settingsProfile", "profile"], ["tokens", "tokens"], ["usage", "usage"], ["appearance", "appearance"],
    ["statuses", "statuses"],
  ] as const) {
    await link(sections, t(key)).click();
    await expect(page).toHaveURL(`/${owner.slug}/settings/${path}`);
    await expect(page.getByRole("heading", { name: t(key), level: 1 })).toBeVisible();
    await expect(link(sections, t(key))).toHaveAttribute("aria-current", "page");
    // The sidebar keeps the single settings entry active for every section.
    await expect(link(sidebar(page), t("settings"))).toHaveAttribute("aria-current", "page");
  }

  await page.goto(`/${owner.slug}/settings`);
  await expect(page).toHaveURL(`/${owner.slug}/settings/statuses`);
});
