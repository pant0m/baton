import { expect, test, type Locator, type Page } from "@playwright/test";
import { t, type MessageKey } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { expectDialogReachableAcrossViewports } from "./support/layout";
import { webUrl } from "./support/ports";
import { workspace } from "./support/work";

const button = (root: Page | Locator, key: MessageKey) => root.getByRole("button", { name: t(key), exact: true });
const field = (root: Page | Locator, key: MessageKey) => root.getByLabel(t(key), { exact: true });

test("the agent builder converses, keeps an unfinished draft and creates the agent in one click", async ({ page, context }) => {
  test.setTimeout(90_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await withDaemon(page, owner.id, async () => {
    await page.goto(`/${owner.slug}/agents`);
    await button(page, "agentGenerate").click();
    const builder = page.getByRole("dialog", { name: t("agentGenerate"), exact: true });
    const composer = field(builder, "agentGeneratePrompt");
    const conversation = builder.getByRole("list", { name: t("agentBuilderConversation"), exact: true });

    await test.step("A role preset fills the composer and Enter sends it", async () => {
      await button(builder, "agentBuilderRoleReviewer").click();
      await expect(composer).toHaveValue(t("agentBuilderRoleReviewerPrompt"));
      await composer.press("Enter");
      await expect(conversation.getByText("Drafted a release reviewer. Should it also check release notes?", { exact: true }))
        .toBeVisible();
      await expect(field(builder, "agentName")).toHaveValue("Draft release reviewer");
      const starter = builder.getByRole("group", { name: t("agentConversationStarterNumber", { number: 1 }), exact: true });
      await expect(field(starter, "agentConversationStarterLabel")).toHaveValue("Release check");
      await expect(field(builder, "agentVisibility")).toHaveValue("workspace");
    });

    await test.step("A follow-up keeps manual edits and picks a listed model", async () => {
      await field(builder, "agentName").fill("Release gatekeeper");
      await composer.fill("Use the runtime model");
      await composer.press("Shift+Enter");
      await composer.pressSequentially("and keep it private");
      await expect(composer).toHaveValue("Use the runtime model\nand keep it private");
      await composer.press("Enter");
      await expect(conversation.getByText("Updated the draft after 2 earlier messages.", { exact: true })).toBeVisible();
      await expect(field(builder, "agentName")).toHaveValue("Release gatekeeper");
      await expect(builder.getByRole("combobox", { name: t("agentModel"), exact: true })).toHaveValue("baton-e2e/fake-pi-1.6.1");
      await expect(field(builder, "agentVisibility")).toHaveValue("private");
      await expectDialogReachableAcrossViewports(page, builder, [composer, field(builder, "agentInstructions"),
        builder.getByRole("group", { name: t("agentConversationStarterNumber", { number: 1 }), exact: true })]);
    });

    await test.step("Closing keeps the unfinished draft for the next visit", async () => {
      await button(builder, "cancel").click();
      await expect(builder).toBeHidden();
      await button(page, "agentGenerate").click();
      await expect(builder.getByText(/Release gatekeeper/u)).toBeVisible();
      await button(builder, "agentBuilderResume").click();
      await expect(field(builder, "agentName")).toHaveValue("Release gatekeeper");
      await expect(conversation.getByRole("listitem")).toHaveCount(4);
    });

    await test.step("Create the agent directly and open it", async () => {
      await button(builder, "agentCreateSubmit").click();
      await expect(page.getByRole("heading", { name: "Release gatekeeper", exact: true })).toBeVisible();
      await expect(page.getByText("Release check", { exact: true })).toBeVisible();
      await page.goto(`/${owner.slug}/agents`);
      await button(page, "agentGenerate").click();
      await expect(composer).toBeVisible();
      await expect(button(builder, "agentBuilderResume")).toHaveCount(0);
    });
  });
});
