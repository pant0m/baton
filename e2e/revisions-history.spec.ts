import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { webUrl } from "./support/ports";
import { workspace, write } from "./support/work";

type RevisionList = { current_sha256: string; revisions: { revision: number; source_kind: string; content_sha256: string }[] };

async function revisionList(page: Page, workspaceId: string, path: string) {
  const response = await page.request.get(path, { headers: { "X-Workspace-ID": workspaceId } });
  expect(response.status()).toBe(200);
  return await response.json() as RevisionList;
}

test("skill version history compares revisions and restores an earlier version", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const created = await write(page, "POST", "/api/skills", owner.id, {
    name: "release-notes", description: "Draft release notes", content: "# Release notes\nList every change.",
    files: [{ rel_path: "templates/summary.md", content: "## Summary" }],
  });
  expect(created.status()).toBe(201);
  const skill = await created.json() as { id: string };
  const path = `/api/skills/${skill.id}`;
  expect((await write(page, "PATCH", path, owner.id, { content: "# Release notes\nList every change.\nGroup by area." })).status()).toBe(200);
  expect((await write(page, "PATCH", path, owner.id, { auto_bind: true })).status()).toBe(200);
  expect((await write(page, "PUT", `${path}/files`, owner.id, { rel_path: "templates/risks.md", content: "## Risks" })).status()).toBe(200);
  expect((await revisionList(page, owner.id, `${path}/revisions`)).revisions.map(item => item.source_kind))
    .toEqual(["update", "update", "create"]);

  await page.goto(`/${owner.slug}/skills/${skill.id}`);
  await page.getByRole("button", { name: t("skillHistoryTitle"), exact: true }).click();
  const dialog = page.getByRole("dialog", { name: t("skillHistoryTitle"), exact: true });
  const list = dialog.getByRole("complementary", { name: t("revisionListLabel"), exact: true });
  const changes = dialog.getByRole("region", { name: t("revisionChangesLabel"), exact: true });
  await expect(list.getByRole("button", { name: /#3/u })).toHaveAttribute("aria-current", "true");
  await expect(list.getByRole("button", { name: /#3/u })).toContainText(t("revisionCurrentBadge"));
  await expect(changes.getByRole("region", { name: "templates/risks.md", exact: true })).toContainText(t("skillHistoryFileAdded"));

  await list.getByRole("button", { name: /#2/u }).click();
  await expect(changes.getByText(t("revisionComparePreviousCaption", { previous: 1, revision: 2 }), { exact: true })).toBeVisible();
  const skillBody = changes.getByRole("region", { name: t("skillContent"), exact: true });
  await expect(skillBody.getByText("Group by area.", { exact: true })).toBeVisible();
  await expect(skillBody.getByText(t("revisionDiffStats", { added: 1, removed: 0 }), { exact: true })).toBeAttached();

  await list.getByRole("button", { name: /#1/u }).click();
  await dialog.getByRole("button", { name: t("revisionCompareWithCurrent"), exact: true }).click();
  await expect(changes.getByText(t("revisionCompareCurrentCaption", { revision: 1 }), { exact: true })).toBeVisible();
  await expect(changes.getByRole("region", { name: "templates/risks.md", exact: true })).toContainText(t("skillHistoryFileDeleted"));

  await dialog.getByRole("button", { name: t("revisionRestore"), exact: true }).click();
  const confirm = page.getByRole("dialog", { name: t("revisionRestoreConfirmTitle", { revision: 1 }), exact: true });
  await expect(confirm).toContainText(t("skillHistoryRestoreBody", { revision: 1 }));
  const restored = page.waitForResponse(response => new URL(response.url()).pathname === `${path}/revisions/1/rollback` &&
    response.request().method() === "POST");
  await confirm.getByRole("button", { name: t("revisionRestore"), exact: true }).click();
  expect((await restored).status()).toBe(200);
  await expect(confirm).toBeHidden();
  await expect(list.getByRole("button", { name: /#4/u })).toHaveAttribute("aria-current", "true");
  await expect(list.getByRole("button", { name: /#4/u })).toContainText(t("revisionSourceRollback"));
  await expect(dialog.getByRole("button", { name: t("revisionRestore"), exact: true })).toHaveCount(0);

  await dialog.getByRole("button", { name: t("close"), exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("templates/risks.md", { exact: true })).toHaveCount(0);
  await expect(page.getByText(/Group by area\./u)).toHaveCount(0);
  await expect(page.getByText("templates/summary.md", { exact: true })).toBeVisible();

  const history = await revisionList(page, owner.id, `${path}/revisions`);
  expect(history.revisions.map(item => item.source_kind)).toEqual(["rollback", "update", "update", "create"]);
  expect(history.current_sha256).toBe(history.revisions[3]!.content_sha256);
});

test("agent prompt history skips settings-only edits and restores instructions from the settings dialog", async ({ page, context }) => {
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const created = await write(page, "POST", "/api/agents", owner.id, {
    name: "Release planner", description: "Plans releases", instructions: "Draft the release plan.",
    conversation_starters: [{ label: "Plan", prompt: "Plan the next release" }],
  });
  expect(created.status()).toBe(201);
  const agent = await created.json() as { id: string };
  const path = `/api/agents/${agent.id}`;
  expect((await write(page, "PATCH", path, owner.id, { max_concurrency: 2, model: "sonnet" })).status()).toBe(200);
  expect((await write(page, "PATCH", path, owner.id, { instructions: "Draft the release plan.\nCall out every risk." })).status()).toBe(200);
  expect((await revisionList(page, owner.id, `${path}/prompt-revisions`)).revisions.map(item => item.source_kind))
    .toEqual(["update", "create"]);

  await page.goto(`/${owner.slug}/agents/${agent.id}`);
  await expect(page.getByRole("heading", { name: "Release planner", level: 1 })).toBeVisible();
  await page.getByRole("button", { name: t("agentMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("agentRuntimeSettings"), exact: true }).click();
  const settings = page.getByRole("dialog", { name: t("agentSettingsDialogLabel"), exact: true });
  await settings.getByRole("button", { name: t("agentPromptHistoryTitle"), exact: true }).click();
  const dialog = page.getByRole("dialog", { name: t("agentPromptHistoryTitle"), exact: true });
  const list = dialog.getByRole("complementary", { name: t("revisionListLabel"), exact: true });
  const changes = dialog.getByRole("region", { name: t("revisionChangesLabel"), exact: true });
  await expect(list.getByRole("button", { name: /#2/u })).toHaveAttribute("aria-current", "true");
  await expect(changes.getByRole("region", { name: t("agentInstructions"), exact: true }).getByText("Call out every risk.", { exact: true }))
    .toBeVisible();
  await expect(changes.getByRole("region", { name: t("agentConversationStarters"), exact: true })).toContainText(t("revisionDiffUnchanged"));

  await list.getByRole("button", { name: /#1/u }).click();
  await dialog.getByRole("button", { name: t("revisionRestore"), exact: true }).click();
  const confirm = page.getByRole("dialog", { name: t("revisionRestoreConfirmTitle", { revision: 1 }), exact: true });
  await confirm.getByRole("button", { name: t("revisionRestore"), exact: true }).click();
  await expect(confirm).toBeHidden();
  await expect(list.getByRole("button", { name: /#3/u })).toHaveAttribute("aria-current", "true");
  await dialog.getByRole("button", { name: t("close"), exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(settings.getByLabel(t("agentInstructions"), { exact: true })).toHaveValue("Draft the release plan.");
  await expect(settings.getByText(t("agentSettingsUnsavedBadge"), { exact: true })).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(settings).toBeHidden();

  const instructions = page.getByRole("heading", { name: t("agentInstructions"), exact: true, level: 2 }).locator("xpath=ancestor::section[1]");
  await expect(instructions).toContainText("Draft the release plan.");
  await expect(instructions).not.toContainText("Call out every risk.");
  const stored = await (await page.request.get(path, { headers: { "X-Workspace-ID": owner.id } })).json() as { model: string; max_concurrency: number };
  expect(stored).toMatchObject({ model: "sonnet", max_concurrency: 2 });
  const history = await revisionList(page, owner.id, `${path}/prompt-revisions`);
  expect(history.revisions.map(item => item.source_kind)).toEqual(["rollback", "update", "create"]);
  expect(history.current_sha256).toBe(history.revisions[2]!.content_sha256);
});
