import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { auditPageA11y, expectDualThemeA11y, setThemeMode } from "./support/a11y";
import { withDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { openSettings, settingsContent } from "./support/settings";
import { createIssue, uploadAttachment, workspace, write } from "./support/work";

test("auditPageA11y detects unlabeled controls, aria-hidden focus traps, positive tabindex, pointer-events-none disabled buttons, low contrast, and horizontal overflow", async ({ page }) => {
  await page.setContent(`
    <!doctype html>
    <html data-theme="light">
      <body style="margin: 0; background: #ffffff; color: #18181b;">
        <button id="unlabeled-btn"><svg width="12" height="12"></svg></button>
        <div aria-hidden="true"><button id="hidden-focusable">Hidden action</button></div>
        <button id="pos-tab" tabindex="3">Jump order</button>
        <button id="dead-disabled" disabled style="pointer-events: none;">Disabled</button>
        <p id="low-contrast" style="color: #b0b0b8; background: #ffffff;">Faint copy</p>
        <div style="width: 2400px; height: 8px;"></div>
      </body>
    </html>
  `);
  await page.setViewportSize({ width: 1280, height: 800 });
  const report = await auditPageA11y(page, "light");
  expect(report.unlabeledControls).toEqual(["button#unlabeled-btn"]);
  expect(report.ariaHiddenFocusable).toEqual(['button#hidden-focusable ("Hidden action")']);
  expect(report.positiveTabIndex).toEqual(['button#pos-tab ("Jump order") [tabindex=3]']);
  expect(report.nonHitTestableDisabledButtons).toEqual(['button#dead-disabled ("Disabled")']);
  expect(report.contrastViolations).toHaveLength(1);
  expect(report.contrastViolations[0]).toContain("p#low-contrast");
  expect(report.horizontalOverflowPx).toBe(1120);
});

test("core workspace surfaces and modal dialogs pass light and dark accessibility, contrast, focus, and split-screen checks", async ({ page, context }) => {
  await context.route((url) => url.origin !== webUrl, (route) => route.abort());
  const owner = await workspace(page);

  // Seed representative data across projects, folders, issues, and docs.
  const folderResp = await write(page, "POST", "/api/project-folders", owner.id, { name: "Platform Core" });
  expect(folderResp.status()).toBe(201);
  const folder = await folderResp.json() as { id: string };

  const projResp = await write(page, "POST", "/api/projects", owner.id, {
    name: "Accessibility Gate",
    status: "in_progress",
    folder_id: folder.id,
  });
  expect(projResp.status()).toBe(201);
  const proj = await projResp.json() as { id: string };

  const issueResp = await write(page, "POST", "/api/issues", owner.id, {
    title: "Verify WCAG contrast across light and dark themes",
    description: "Ensure semantic tokens maintain AA readability.",
    project_id: proj.id,
    priority: "high",
  });
  expect(issueResp.status()).toBe(201);
  const issue = await issueResp.json() as { id: string; identifier: string };

  for (const { value, ...definition } of [
    { name: "Severity", kind: "select", options: ["Low", "High"], value: "High" },
    { name: "Estimate", kind: "number", value: 3 },
    { name: "Spec", kind: "url", value: "https://example.com/spec" },
    { name: "Blocked", kind: "checkbox", value: true },
  ]) {
    const propertyResp = await write(page, "POST", "/api/issue-properties", owner.id, definition);
    expect(propertyResp.status()).toBe(201);
    const property = await propertyResp.json() as { id: string };
    expect((await write(page, "PUT", `/api/issues/${issue.id}/properties/${property.id}`, owner.id, { value })).status()).toBe(200);
  }

  const docResp = await write(page, "POST", "/api/docs", owner.id, {
    title: "Design Token Checklist",
    content: "## Overview\n\n- Semantic surfaces\n- Keyboard focus restoration\n",
  });
  expect(docResp.status()).toBe(201);
  const doc = await docResp.json() as { id: string };

  const commentResp = await write(page, "POST", `/api/docs/${doc.id}/comments`, owner.id, {
    body: "Verify discussion thread contrast in both themes.",
  });
  expect(commentResp.status()).toBe(201);

  const scores = await uploadAttachment(page, owner.id, {
    name: "scores.csv", mimeType: "text/csv", buffer: Buffer.from("check,score\ncontrast,10\nfocus,9\n"),
  });
  const issueCommentResp = await write(page, "POST", `/api/issues/${issue.id}/comments`, owner.id, {
    body: "| Check | Result |\n| --- | --- |\n| Contrast | `pass` |\n| Focus | pass |",
    attachment_ids: [scores.id],
  });
  expect(issueCommentResp.status()).toBe(201);

  // 1. Issues board/list + Create Issue modal + focus ring & Escape focus restoration
  await page.goto(`/${owner.slug}/issues`);
  await expect(page.getByText(issue.identifier).first()).toBeVisible();
  await expectDualThemeA11y(page, "Issues page");

  const quickNewBtn = page.getByRole("button", { name: t("quickNewIssue"), exact: true });
  await quickNewBtn.focus();
  const focusRingVisible = await quickNewBtn.evaluate((el) => {
    const st = getComputedStyle(el);
    return (st.outlineStyle !== "none" && parseFloat(st.outlineWidth) >= 1) || st.boxShadow !== "none";
  });
  expect(focusRingVisible).toBe(true);

  await quickNewBtn.click();
  const createDialog = page.getByRole("dialog", { name: t("issueNew"), exact: true });
  await expect(createDialog).toBeVisible();
  await expectDualThemeA11y(page, "Create Issue dialog");
  await page.keyboard.press("Escape");
  await expect(createDialog).toBeHidden();
  await expect(quickNewBtn).toBeFocused();

  // 2. Issue detail page + `S` quick status modal
  await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
  await expect(page.getByRole("heading", { name: "Verify WCAG contrast across light and dark themes" })).toBeVisible();
  await expect(page.getByRole("group", { name: t("issueCustomProperties"), exact: true }).getByLabel("Estimate", { exact: true })).toHaveValue("3");
  await expectDualThemeA11y(page, "Issue detail page");

  await page.locator("body").click({ position: { x: 8, y: 8 } });
  await page.keyboard.press("s");
  const statusDialog = page.getByRole("dialog").first();
  await expect(statusDialog).toBeVisible();
  await expectDualThemeA11y(page, "Issue quick status dialog");
  await page.keyboard.press("Escape");
  await expect(statusDialog).toBeHidden();

  // 2b. Expanded Markdown table and CSV attachment preview dialogs
  const expandTable = page.getByRole("button", { name: t("richMediaTableExpand"), exact: true });
  await expandTable.focus();
  await page.keyboard.press("Enter");
  const tableDialog = page.getByRole("dialog", { name: t("richMediaTableTitle"), exact: true });
  await expect(tableDialog.getByRole("table", { name: t("richMediaTableTitle"), exact: true })).toBeVisible();
  await expectDualThemeA11y(page, "Markdown table dialog");
  await page.keyboard.press("Escape");
  await expect(tableDialog).toBeHidden();
  await expect(expandTable).toBeFocused();

  await page.getByRole("region", { name: t("issueAttachments"), exact: true })
    .getByRole("button", { name: t("attachmentPreviewOpen", { name: "scores.csv" }), exact: true }).click();
  const previewDialog = page.getByRole("dialog", { name: "scores.csv", exact: true });
  await expect(previewDialog.getByRole("table", { name: "scores.csv", exact: true })).toBeVisible();
  await expectDualThemeA11y(page, "CSV attachment preview dialog");
  await previewDialog.getByRole("button", { name: t("attachmentPreviewRawView"), exact: true }).click();
  await expect(previewDialog.getByRole("region", { name: "scores.csv", exact: true })).toBeVisible();
  await expectDualThemeA11y(page, "Raw attachment preview dialog");
  await page.keyboard.press("Escape");
  await expect(previewDialog).toBeHidden();

  // 3. Projects list & Project overview (with progress trend & recent activity truncation) + 13-inch split-screen check
  await page.goto(`/${owner.slug}/projects`);
  await expect(page.getByRole("link", { name: "Accessibility Gate" })).toBeVisible();
  await expectDualThemeA11y(page, "Projects page (1280x800)");

  await page.setViewportSize({ width: 900, height: 760 });
  await expectDualThemeA11y(page, "Projects page (900x760 split-screen)");
  await page.setViewportSize({ width: 1280, height: 800 });

  await page.goto(`/${owner.slug}/projects/${proj.id}?tab=overview`);
  await expect(page.getByRole("heading", { name: "Accessibility Gate" })).toBeVisible();
  await expectDualThemeA11y(page, "Project overview page (1280x800)");

  await page.setViewportSize({ width: 900, height: 760 });
  await expectDualThemeA11y(page, "Project overview page (900x760 split-screen)");
  await page.setViewportSize({ width: 1280, height: 800 });

  // 4. Document page + Discussion inspector
  await page.goto(`/${owner.slug}/docs/${doc.id}`);
  await expect(page.locator(".ProseMirror").first()).toBeVisible();
  await page.getByRole("button", { name: new RegExp(t("docTabComments"), "u") }).click();
  await expect(page.getByText("Verify discussion thread contrast in both themes.")).toBeVisible();
  await expectDualThemeA11y(page, "Document workspace + discussion inspector");

  // 5. Chats & Team Agents pages
  await page.goto(`/${owner.slug}/chats`);
  await expect(page.getByRole("navigation", { name: t("workspaceNav"), exact: true })).toBeVisible();
  await expectDualThemeA11y(page, "Chats page");

  await page.goto(`/${owner.slug}/agents`);
  await expect(page.getByRole("heading", { name: t("agents"), level: 1 })).toBeVisible();
  await expectDualThemeA11y(page, "Agents hub page");

  await page.goto(`/${owner.slug}/skills`);
  await page.getByRole("button", { name: t("skillImport"), exact: true }).click();
  const skillImportDialog = page.getByRole("dialog", { name: t("skillImport"), exact: true });
  await expect(skillImportDialog).toBeVisible();
  await skillImportDialog.getByRole("tab", { name: t("skillImportGitHub"), exact: true }).click();
  await skillImportDialog.getByRole("button", { name: /gemini-frontend-design/u }).click();
  await expectDualThemeA11y(page, "Skill import GitHub presets dialog");
  await page.keyboard.press("Escape");
  await expect(skillImportDialog).toBeHidden();

  // 6. Command Palette (⌘K) & Settings PanelDialog in both themes
  await page.keyboard.press("Control+k");
  const palette = page.getByRole("dialog", { name: t("commandPaletteLabel"), exact: true });
  await expect(palette).toBeVisible();
  await expectDualThemeA11y(page, "Command palette dialog");
  await page.keyboard.press("Escape");
  await expect(palette).toBeHidden();

  const settings = await openSettings(page);
  await expectDualThemeA11y(page, "Settings panel dialog");
  await page.keyboard.press("Escape");
  await expect(settings).toBeHidden();

  // 7. Issue properties settings and the property dialog
  await openSettings(page, "issuePropertiesNav");
  const propertySettings = settingsContent(page, "issuePropertiesNav");
  await expect(propertySettings.getByText("Severity", { exact: true })).toBeVisible();
  await expectDualThemeA11y(page, "Issue properties settings");
  const newProperty = propertySettings.getByRole("button", { name: t("issuePropertyNew"), exact: true });
  await newProperty.click();
  const propertyDialog = page.getByRole("dialog", { name: t("issuePropertyNew"), exact: true });
  await expect(propertyDialog).toBeVisible();
  await expectDualThemeA11y(page, "Issue property dialog");
  await page.keyboard.press("Escape");
  await expect(propertyDialog).toBeHidden();
  await expect(newProperty).toBeFocused();

  await setThemeMode(page, "light");
});

test("skill version history and agent prompt history dialogs pass light and dark accessibility, contrast and split-screen checks", async ({ page, context }) => {
  await context.route((url) => url.origin !== webUrl, (route) => route.abort());
  const owner = await workspace(page);
  await page.setViewportSize({ width: 1280, height: 800 });

  const skillResp = await write(page, "POST", "/api/skills", owner.id, {
    name: "contrast-review", description: "Check contrast", content: "# Contrast\nUse semantic tokens.",
    files: [{ rel_path: "checks/tokens.md", content: "- surface\n- ink" }],
  });
  expect(skillResp.status()).toBe(201);
  const skill = await skillResp.json() as { id: string };
  expect((await write(page, "PATCH", `/api/skills/${skill.id}`, owner.id, {
    description: "Check contrast in both themes", content: "# Contrast\nUse semantic tokens.\nAudit dark mode.",
  })).status()).toBe(200);
  const agentResp = await write(page, "POST", "/api/agents", owner.id, { name: "Contrast reviewer", instructions: "Review contrast." });
  expect(agentResp.status()).toBe(201);
  const agent = await agentResp.json() as { id: string };
  expect((await write(page, "PATCH", `/api/agents/${agent.id}`, owner.id, { instructions: "Review contrast.\nCheck both themes." })).status()).toBe(200);

  await page.goto(`/${owner.slug}/skills/${skill.id}`);
  const historyButton = page.getByRole("button", { name: t("skillHistoryTitle"), exact: true });
  await historyButton.click();
  const skillHistory = page.getByRole("dialog", { name: t("skillHistoryTitle"), exact: true });
  await expect(skillHistory.getByText("Audit dark mode.", { exact: true })).toBeVisible();
  await expectDualThemeA11y(page, "Skill version history dialog (1280x800)");
  await page.setViewportSize({ width: 900, height: 760 });
  await expectDualThemeA11y(page, "Skill version history dialog (900x760 split-screen)");
  await page.setViewportSize({ width: 1280, height: 800 });

  await skillHistory.getByRole("button", { name: /#1/u }).click();
  await skillHistory.getByRole("button", { name: t("revisionRestore"), exact: true }).click();
  const confirm = page.getByRole("dialog", { name: t("revisionRestoreConfirmTitle", { revision: 1 }), exact: true });
  await expect(confirm).toBeVisible();
  await expectDualThemeA11y(page, "Skill version restore confirmation");
  await page.keyboard.press("Escape");
  await expect(confirm).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(skillHistory).toBeHidden();
  await expect(historyButton).toBeFocused();

  await page.goto(`/${owner.slug}/agents/${agent.id}`);
  await page.getByRole("button", { name: t("agentPromptHistoryTitle"), exact: true }).click();
  const promptHistory = page.getByRole("dialog", { name: t("agentPromptHistoryTitle"), exact: true });
  await expect(promptHistory.getByText("Check both themes.", { exact: true })).toBeVisible();
  await expectDualThemeA11y(page, "Agent prompt history dialog (1280x800)");
  await page.setViewportSize({ width: 900, height: 760 });
  await expectDualThemeA11y(page, "Agent prompt history dialog (900x760 split-screen)");
  await page.setViewportSize({ width: 1280, height: 800 });
  await setThemeMode(page, "light");
});

test("the agent builder dialog passes light and dark accessibility, contrast and split-screen checks", async ({ page, context }) => {
  await context.route((url) => url.origin !== webUrl, (route) => route.abort());
  const owner = await workspace(page);
  await page.setViewportSize({ width: 1280, height: 800 });

  await withDaemon(page, owner.id, async () => {
    await page.goto(`/${owner.slug}/agents`);
    await page.getByRole("button", { name: t("agentGenerate"), exact: true }).click();
    const builder = page.getByRole("dialog", { name: t("agentGenerate"), exact: true });
    await expect(builder.getByRole("button", { name: t("agentBuilderRoleReviewer"), exact: true })).toBeVisible();
    await expectDualThemeA11y(page, "Agent builder before the first message");

    const composer = builder.getByLabel(t("agentGeneratePrompt"), { exact: true });
    await composer.fill("A release reviewer that keeps the changelog current");
    await composer.press("Enter");
    await expect(builder.getByLabel(t("agentName"), { exact: true })).toHaveValue("Draft release reviewer");
    await expectDualThemeA11y(page, "Agent builder with a draft (1280x800)");

    await page.setViewportSize({ width: 900, height: 760 });
    await expectDualThemeA11y(page, "Agent builder with a draft (900x760 split-screen)");
    await page.setViewportSize({ width: 1280, height: 800 });
    await setThemeMode(page, "light");
  });
});

test("tool call privacy and transcript purge surfaces pass light and dark accessibility checks", async ({ page, context }) => {
  test.setTimeout(120_000);
  await context.route((url) => url.origin !== webUrl, (route) => route.abort());
  const owner = await workspace(page);
  await page.setViewportSize({ width: 1280, height: 800 });

  await withDaemon(page, owner.id, async (daemon) => {
    const response = await write(page, "POST", "/api/agents", owner.id, {
      name: "Settings reader", runtime_id: daemon.runtimeId, model: "baton-e2e/fake-pi-1.6.1", tool_details_visibility: "restricted",
    });
    expect(response.status()).toBe(201);
    const agent = await response.json() as { id: string };

    await page.goto(`/${owner.slug}/agents/${agent.id}`);
    await page.getByRole("button", { name: t("agentMoreActions"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("agentRuntimeSettings"), exact: true }).click();
    const settings = page.getByRole("dialog", { name: t("agentSettingsDialogLabel"), exact: true });
    await expect(settings.getByLabel(t("agentToolDetailsVisibility"), { exact: true })).toHaveValue("restricted");
    await expectDualThemeA11y(page, "Agent settings with tool call details visibility");
    await page.keyboard.press("Escape");
    await expect(settings).toBeHidden();

    await page.goto(`/${owner.slug}/issues`);
    const issue = await createIssue(page, "[e2e:privacy] Read the deploy settings", {
      status: "in_progress", assignee: `agent:${agent.id}`,
    });
    let runId = "";
    await expect.poll(async () => {
      const runs = await page.request.get(`/api/issues/${issue.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
      const run = ((await runs.json()) as { runs: { id: string; status: string }[] }).runs[0];
      runId = run?.id ?? "";
      return run?.status;
    }, { timeout: 30_000 }).toBe("completed");

    await page.goto(`/${owner.slug}/runs/${runId}`);
    const purge = page.getByRole("button", { name: t("runPurgeTranscript"), exact: true });
    await expect(purge).toBeVisible();
    await expectDualThemeA11y(page, "Run page with the transcript purge action");
    await purge.click();
    const confirm = page.getByRole("dialog", { name: t("runPurgeTranscript"), exact: true });
    await expect(confirm).toBeVisible();
    await expectDualThemeA11y(page, "Transcript purge confirmation dialog");
    await confirm.getByRole("button", { name: t("runPurgeTranscript"), exact: true }).click();
    await expect(page.getByText(t("runTranscriptPurgedNotice"), { exact: true })).toBeVisible();
    await expectDualThemeA11y(page, "Run page after a transcript purge");
    await setThemeMode(page, "light");
  });
});

test("the runtimes page and its machine rename and sharing dialogs pass light and dark accessibility, contrast and split-screen checks", async ({ page, context }) => {
  await context.route((url) => url.origin !== webUrl, (route) => route.abort());
  const owner = await workspace(page);
  await page.setViewportSize({ width: 1280, height: 800 });

  await withDaemon(page, owner.id, async (daemon) => {
    await page.goto(`/${owner.slug}/runtimes`);
    const row = page.getByRole("row", { name: new RegExp(daemon.machineName, "u") });
    await expect(row.getByText(t("runtimeSharingWorkspace"), { exact: true })).toBeVisible();
    await expectDualThemeA11y(page, "Runtimes page with machine sharing (1280x800)");
    await page.setViewportSize({ width: 900, height: 760 });
    await expectDualThemeA11y(page, "Runtimes page with machine sharing (900x760 split-screen)");
    await page.setViewportSize({ width: 1280, height: 800 });

    const actions = row.getByRole("button", { name: t("runtimeMachineActionsNamed", { name: daemon.machineName }), exact: true });
    await actions.click();
    await page.getByRole("menuitem", { name: t("runtimeSharingSettings"), exact: true }).click();
    const sharing = page.getByRole("dialog", { name: t("runtimeSharingTitle", { name: daemon.machineName }), exact: true });
    await sharing.getByRole("radio", { name: t("runtimeSharingMembers"), exact: true }).click();
    await expect(sharing.getByRole("searchbox", { name: t("runtimeSharingSearch"), exact: true })).toBeVisible();
    await expectDualThemeA11y(page, "Runtime sharing dialog (1280x800)");
    await page.setViewportSize({ width: 900, height: 760 });
    await expectDualThemeA11y(page, "Runtime sharing dialog (900x760 split-screen)");
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.keyboard.press("Escape");
    await expect(sharing).toBeHidden();
    await expect(actions).toBeFocused();

    await actions.click();
    await page.getByRole("menuitem", { name: t("runtimeRenameMachine"), exact: true }).click();
    const rename = page.getByRole("dialog", { name: t("runtimeRenameMachine"), exact: true });
    await expect(rename.getByLabel(t("runtimeMachineNameLabel"), { exact: true })).toHaveValue(daemon.machineName);
    await expectDualThemeA11y(page, "Rename machine dialog");
    await page.keyboard.press("Escape");
    await expect(rename).toBeHidden();
    await expect(actions).toBeFocused();
    await setThemeMode(page, "light");
  });
});
