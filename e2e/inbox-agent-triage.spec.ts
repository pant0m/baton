import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withMultiCLIDaemon } from "./support/daemon";
import { chooseIssueProperty, workspace, write } from "./support/work";

test("a private agent creates a task through chat and the requester triages it from Inbox", async ({ page }) => {
  test.setTimeout(75_000);
  const owner = await workspace(page);
  const { user } = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };

  await withMultiCLIDaemon(page, owner.id, async daemon => {
    const agent = await write(page, "POST", "/api/agents", owner.id, {
      name: "Staging planner", runtime_id: daemon.runtimes.claude, visibility: "private",
    });
    expect(agent.status()).toBe(201);
    const { id: agentId } = await agent.json() as { id: string };

    await page.goto(`/${owner.slug}/issues`);
    await page.getByRole("button", { name: t("issueNew"), exact: true }).click();
    const dialog = page.getByRole("dialog", { name: t("issueNew"), exact: true });
    await dialog.getByRole("button", { name: t("issueCreateSwitchToAgent"), exact: true }).click();
    await dialog.getByLabel(t("issueCreateAgent")).selectOption(agentId);
    await dialog.getByLabel(t("issueCreateAgentPrompt")).fill("Create an issue to verify the staging rollout.");
    await dialog.getByRole("button", { name: t("issueCreateAgentSubmit") }).click();
    await expect(page).toHaveURL(new RegExp(`/${owner.slug}/chats/[a-f0-9-]+$`, "u"));
    await expect(page.getByText(/^Created /u)).toBeVisible({ timeout: 25_000 });

    await page.goto(`/${owner.slug}/inbox`);
    const row = page.getByRole("listitem").filter({ hasText: "Verify staging rollout" });
    await expect(row.getByText(t("issueCreatedOnBehalf", { agent: "Staging planner", user: user.name }))).toBeVisible();
    await row.getByRole("button", { name: /Verify staging rollout/u }).click();
    const pane = page.getByRole("region", { name: t("inboxIssuePane"), exact: true });
    await expect(pane.getByText("Check the canary before promoting the release.")).toBeVisible();

    const bar = pane.getByRole("toolbar", { name: t("inboxActionBar") });
    const statusWrite = page.waitForResponse(response =>
      response.request().method() === "PATCH" && new URL(response.url()).pathname.startsWith("/api/issues/"));
    await chooseIssueProperty(bar, "issueStatus", t("statusInProgress"));
    const confirmed = await statusWrite;
    expect(confirmed.status()).toBe(200);
    expect(await confirmed.json()).toMatchObject({ status_key: "in_progress" });
    await expect(bar.getByRole("button", { name: t("issueStatus"), exact: true })).toHaveText(t("statusInProgress"));
    await expect(page).toHaveURL(`/${owner.slug}/inbox`);
    await pane.getByRole("link", { name: t("inboxOpenInIssuePage"), exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/${owner.slug}/issues/`, "u"));
    await expect(page.getByRole("heading", { name: "Verify staging rollout", exact: true })).toBeVisible();
    await expect(page.getByText(t("issueSubscribedByAgent"))).toBeVisible();
  });
});
