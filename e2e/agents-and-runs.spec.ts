import { existsSync } from "node:fs";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { expect, test, type Locator, type Page } from "@playwright/test";
import { t, type MessageKey } from "../packages/views/i18n";
import { releasePi, withDaemon, type TestDaemon } from "./support/daemon";
import { signalGroup } from "./support/env";
import { expectDialogReachableAcrossViewports } from "./support/layout";
import { webUrl } from "./support/ports";
import { observeRealtime } from "./support/realtime";
import { chooseIssueProperty, column, createIssue, issueLink, switchIssueLayout, workspace } from "./support/work";

type Run = { id: string; status: string; attempt: number; retry_of_run_id: string | null; failure_kind: string | null };
type ButtonKey = MessageKey;
const button = (root: Page | Locator, key: ButtonKey) => root.getByRole("button", { name: t(key), exact: true });
const dialog = (page: Page, key: ButtonKey) => page.getByRole("dialog", { name: t(key), exact: true });
const field = (root: Page | Locator, key: ButtonKey) => root.getByLabel(t(key), { exact: true });
const status = (page: Page) => button(page, "issueStatus");
const agentName = "Release reviewer";
const skillName = "release-check";
const mcpName = "release_service";

async function bindProject(page: Page, slug: string, daemon: TestDaemon) {
  await page.goto(`/${slug}/runtimes`);
  const runtime = page.getByRole("row").filter({ hasText: daemon.machineName });
  await expect(runtime.getByRole("cell", { name: "pi 1.6.1", exact: true })).toBeVisible();
  await expect(runtime.getByText(t("runtimeOnline"), { exact: true })).toBeVisible();

  await page.getByRole("link", { name: t("projects"), exact: true }).click();
  await button(page, "projectCreate").click();
  await field(page.getByRole("dialog"), "projectCreateTitle").fill("Release project");
  await button(page.getByRole("dialog"), "projectCreateSubmit").click();
  await expect(page.getByRole("heading", { name: "Release project", exact: true })).toBeVisible();
  const projectId = new URL(page.url()).pathname.split("/").at(-1)!;
  await button(page, "projectAddLocalDirectory").click();
  const picker = dialog(page, "projectAddLocalDirectory");
  await field(picker, "projectMachine").selectOption(daemon.runtimeId);
  await picker.getByRole("button", { name: "example-project", exact: true }).click();
  await expect(field(picker, "projectDirectoryManualPath")).toHaveValue(daemon.projectDir);
  await button(picker, "projectChooseCurrentDirectory").click();
  await expect(picker).toBeHidden();
  await expect(page.getByText(daemon.projectDir, { exact: true })).toBeVisible();
  return projectId;
}

async function generateAgent(page: Page, slug: string) {
  await page.goto(`/${slug}/agents`);
  await button(page, "agentGenerate").click();
  const generation = dialog(page, "agentGenerate");
  await field(generation, "agentGeneratePrompt").fill("Review releases for the team");
  await button(generation, "agentGenerateDraft").click();
  await expect(field(generation, "agentName")).toHaveValue("Draft release reviewer");
  await expect(field(generation, "agentDescription")).toHaveValue("Review releases for the team");
  await expect(field(generation, "agentInstructions")).toHaveValue("Review changes and leave a progress comment.");
  // A follow-up request revises the draft on the right and keeps the hand-edited name.
  await field(generation, "agentName").fill(agentName);
  await field(generation, "agentGeneratePrompt").fill("Review releases and check the notes");
  await button(generation, "agentGenerateRevise").click();
  await expect(field(generation, "agentDescription")).toHaveValue("Review releases and check the notes");
  await expect(field(generation, "agentName")).toHaveValue(agentName);
  // Two requests and two replies; the second reply saw the first exchange.
  const conversation = generation.getByRole("list", { name: t("agentBuilderConversation"), exact: true });
  await expect(conversation.getByRole("listitem")).toHaveCount(4);
  await expect(conversation.getByText("Updated the draft after 2 earlier messages.", { exact: true })).toBeVisible();
  await expectDialogReachableAcrossViewports(page, generation,
    [field(generation, "agentGeneratePrompt"), button(generation, "agentGenerateRevise"), field(generation, "agentInstructions")]);
  await button(generation, "agentBuilderMoreSettings").click();
  const draft = dialog(page, "agentReviewDraft");
  await expect(field(draft, "agentName")).toHaveValue(agentName);
  await expectDialogReachableAcrossViewports(page, draft, [field(draft, "agentName"), field(draft, "agentInstructions")]);
  await button(draft, "agentCreateSubmit").click();
  const done = dialog(page, "agentCreated");
  await button(done, "agentOpenCreated").click();
  await expect(page.getByRole("heading", { name: agentName, exact: true })).toBeVisible();
  return page.url();
}

async function importSkill(page: Page, slug: string, projectDir: string, agentUrl: string) {
  const folder = join(projectDir, skillName);
  await mkdir(join(folder, "scripts"), { recursive: true });
  await writeFile(join(folder, "SKILL.md"), "---\nname: release-check\ndescription: Check a release before review.\n---\nReview the release notes.\n");
  await writeFile(join(folder, "scripts", "check.sh"), "#!/bin/sh\nexit 0\n");
  await page.goto(`/${slug}/skills`);
  for (const expectedStatus of [201, 409]) {
    await button(page, "skillImport").click();
    const upload = dialog(page, "skillImport");
    await expect(upload.getByText(t("skillTrustNotice"), { exact: true })).toBeVisible();
    await field(upload, "skillUploadFolder").setInputFiles(folder);
    const submitted = page.waitForResponse(response =>
      new URL(response.url()).pathname === "/api/skills/import/upload" && response.request().method() === "POST");
    await button(upload, "skillImportSubmit").click();
    expect((await submitted).status()).toBe(expectedStatus);
    if (expectedStatus === 409) {
      await expect(upload.getByRole("heading", { name: t("skillConflictTitle"), exact: true })).toBeVisible();
      await button(upload, "skillConflictOverwrite").click();
    }
    await expect(upload).toBeHidden();
    await expect(page.getByRole("link", { name: skillName, exact: true })).toBeVisible();
  }

  await page.goto(agentUrl);
  await field(page, "agentBindSkill").selectOption({ label: skillName });
  await button(page, "agentBindSkill").click();
  await expect(page.getByRole("switch", {
    name: t("bindingToggleNamed", { name: skillName }), exact: true,
  })).toBeChecked();
}

async function configureMcp(page: Page, slug: string, workspaceId: string, agentUrl: string) {
  const secret = "Bearer e2e-write-only-header";
  const url = "http://127.0.0.1:1/mcp";
  await page.goto(`/${slug}/settings/mcp`);
  await button(page, "mcpCreate").click();
  const create = dialog(page, "mcpCreate");
  await field(create, "mcpName").fill(mcpName);
  await field(create, "mcpTransport").selectOption("http");
  await field(create, "mcpUrl").fill(url);
  await button(create, "mcpHeaderAdd").click();
  await field(create, "mcpHeaderKey").fill("Authorization");
  await field(create, "mcpHeaderValue").fill(secret);
  await button(create, "save").click();
  await expect(create).toBeHidden();
  const editName = t("mcpEditNamed", { name: mcpName });
  await page.getByRole("button", { name: editName, exact: true }).click();
  const edit = dialog(page, "mcpEdit");
  await expect(field(edit, "mcpUrl")).toHaveValue("");
  await expect(edit.getByText("Authorization", { exact: true })).toBeVisible();
  await expect(edit.getByText(t("agentEnvConfigured"), { exact: true })).toBeVisible();
  await expect(field(edit, "mcpHeaderValue")).toHaveCount(0);
  await button(edit, "cancel").click();

  const listed = await page.request.get("/api/mcp-servers", { headers: { "X-Workspace-ID": workspaceId } });
  expect(listed.status()).toBe(200);
  const body = await listed.text();
  expect(body).toContain("Authorization");
  expect(body).not.toContain(secret);
  expect(body).not.toContain(url);

  await page.goto(agentUrl);
  await field(page, "agentAssignMCP").selectOption({ label: mcpName });
  await button(page, "agentAssignMCP").click();
  await expect(page.getByRole("switch", {
    name: t("bindingToggleNamed", { name: mcpName }), exact: true,
  })).toBeChecked();
}

async function issueRuns(page: Page, workspaceId: string, issueId: string) {
  const response = await page.request.get(`/api/issues/${issueId}/runs`, { headers: { "X-Workspace-ID": workspaceId } });
  expect(response.status()).toBe(200);
  return ((await response.json()) as { runs: Run[] }).runs;
}

async function waitForRun(page: Page, workspaceId: string, issueId: string, attempt: number, state: string) {
  let matched: Run | undefined;
  await expect.poll(async () => {
    const runs = await issueRuns(page, workspaceId, issueId);
    matched = runs.find(run => run.attempt === attempt);
    return matched?.status;
  }, { timeout: 15_000, message: `Attempt ${attempt} of issue ${issueId} reaches ${state}` }).toBe(state);
  return matched!;
}

async function expectPiTerminated(daemon: TestDaemon, run: Run) {
  const pid = Number(await readFile(join(daemon.markers, `${run.id}-pid`), "utf8"));
  expect(pid).toBeGreaterThan(0);
  await expect.poll(() => existsSync(join(daemon.markers, `${run.id}-terminated`))).toBe(true);
  await expect.poll(() => signalGroup(pid, 0)).toBe(false);
}

function documentRequests(...pages: Page[]) {
  const navigations: string[] = [];
  for (const page of pages) {
    page.on("request", request => {
      if (request.isNavigationRequest() && request.frame() === page.mainFrame()) navigations.push(request.url());
    });
  }
  return navigations;
}

test("agents collaborate and run on a real daemon", async ({ page, context }) => {
  test.setTimeout(120_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const boardPath = `/${owner.slug}/issues`;

  await withDaemon(page, owner.id, async daemon => {
    const project = await test.step("See the online runtime and bind its local directory", () => bindProject(page, owner.slug, daemon));
    const agentUrl = await test.step("Generate and edit an agent draft", () => generateAgent(page, owner.slug));
    const assignee = `agent:${new URL(agentUrl).pathname.split("/").at(-1)!}`;

    await test.step("Import and bind a skill after resolving a real name conflict", async () => {
      await importSkill(page, owner.slug, daemon.projectDir, agentUrl);
    });
    await test.step("Assign shared MCP with a write-only header", () => configureMcp(page, owner.slug, owner.id, agentUrl));

    await test.step("Defer a backlog start, then follow a comment run live", async () => {
      await page.goto(boardPath);
      const unrelated = "Unassigned issue";
      await createIssue(page, unrelated, { assignee: "none" });
      const title = "[e2e:collaborate] Review the release";
      const issue = await createIssue(page, title, { status: "backlog", assignee, project });
      expect(await issueRuns(page, owner.id, issue.id)).toEqual([]);
      const issuePage = await context.newPage();
      const issueSocket = await observeRealtime(issuePage);
      await issuePage.goto(`/${owner.slug}/issues/${issue.identifier}`);
      await issueSocket.connected();
      const activity = issuePage.getByRole("region", { name: t("issueActivityHeading"), exact: true });
      await expect(activity).toBeVisible();
      await expect(activity.getByRole("link", { name: t("runViewLogs"), exact: true })).toHaveCount(0);
      await chooseIssueProperty(issuePage, "issueStatus", t("statusInProgress"));
      await issuePage.getByRole("dialog", { name: t("issueBacklogStartTitle"), exact: true })
        .getByRole("button", { name: t("issueBacklogDefer"), exact: true }).click();
      await expect(status(issuePage)).toHaveText(t("statusInProgress"));
      await expect(button(issuePage, "issueStartDeferred")).toBeVisible();
      expect(await issueRuns(page, owner.id, issue.id)).toEqual([]);
      await expect(issuePage.getByRole("button", { name: `${agentName} · ${t("commentRecipientStart")}`, exact: true })).toBeVisible();
      const brief = "Check the release notes before delivery.";
      await field(issuePage, "issueCommentBody").fill(brief);
      await button(issuePage, "issueSend").click();
      const run = await waitForRun(page, owner.id, issue.id, 1, "running");
      const thread = activity.getByRole("region", { name: t("issueRunCommentThread"), exact: true }).filter({ hasText: brief });
      await expect(thread.getByText(t("issueRunAwaitingAgent"), { exact: true })).toBeVisible();
      await expect(button(thread, "runFullLog")).toBeVisible();
      await expect(button(thread, "runStop")).toBeVisible();
      await expect(issuePage.getByText(t("issueAgentWorking", { name: agentName }), { exact: true })).toBeVisible();
      const runList = issuePage.getByRole("region", { name: t("runLogs"), exact: true });
      await expect(runList.getByRole("link", { name: t("issueRunOpenLatest"), exact: true })).toHaveAttribute("href", `/${owner.slug}/runs/${run.id}`);
      await expect(issueLink(column(page, t("statusInProgress")), title)).toBeVisible();
      const logs = await context.newPage();
      const logSocket = await observeRealtime(logs);
      await logs.goto(`/${owner.slug}/runs/${run.id}`);
      await logSocket.connected();
      await expect(logs.getByText(t("runLogsEmpty"), { exact: true })).toBeVisible();
      const navigations = documentRequests(logs, issuePage, page);

      await releasePi(daemon, run.id, "stream");
      await expect(thread.getByText(/baton_cli/u)).toBeVisible();
      await button(thread, "runLiveExpand").click();
      await expect(thread.getByRole("list", { name: t("runLiveRecentSteps"), exact: true })).toBeVisible();
      const tool = logs.getByRole("button", { name: /baton_cli/u });
      const reply = logs.getByRole("button", { name: t("runStepReply") });
      await expect(tool).toContainText(t("runToolRunning"));
      await expect(tool).toHaveAttribute("aria-current", "step");
      await reply.click();
      await expect(logs.getByText(/^Reviewing the project in real time/u)).toBeVisible();
      await expect(logs.getByRole("heading", { name: t("runToolArguments") })).toBeHidden();
      await tool.click();
      await expect(logs.getByText(daemon.projectDir)).toBeVisible();

      await releasePi(daemon, run.id, "finish");
      await expect(logs.getByText(t("runCompleted"), { exact: true })).toBeVisible();
      await expect(tool).toContainText(t("runToolCompleted"));
      await tool.click();
      await expect(logs.getByText("Posted comment and moved issue")).toBeVisible();
      await logs.getByText(t("runUsageByModel"), { exact: true }).click();
      const usage = logs.getByRole("row").filter({ hasText: "fake-pi-1.6.1" });
      await expect(usage.getByRole("cell", { name: "214", exact: true })).toBeVisible();
      const comment = thread.getByRole("article").filter({ hasText: "Review is ready from fake Pi." });
      await expect(comment.getByText(agentName, { exact: true })).toBeVisible();
      await expect(button(thread, "runStop")).toHaveCount(0);
      await expect(field(thread, "issueReplyBody")).toBeVisible();
      await expect(thread.getByText(/条动态$/u)).toBeVisible();
      await expect(runList.getByRole("listitem").filter({ hasText: brief })).toContainText(t("runCompleted"));
      await expect(status(issuePage)).toHaveText(t("statusInReview"));
      await expect(issueLink(column(page, t("statusInReview")), title)).toBeVisible();
      expect(navigations).toEqual([]);

      const { user } = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };
      await expect(button(issuePage, "issueAssignee")).toHaveText(user.name);
      const filterAssignee = async (name: string) => {
        await page.getByRole("button", { name: new RegExp(`^${t("issueFilterButton")}(?: |$)`, "u") }).click();
        const menu = dialog(page, "issueFilterButton");
        await menu.getByRole("searchbox").fill(name);
        await menu.getByRole("button", { name: `${t("issueFilterFacetAssignee")} · ${name}`, exact: true }).click();
        await page.keyboard.press("Escape");
      };
      await filterAssignee(agentName);
      await expect(issueLink(page, title)).toBeHidden();
      await filterAssignee(user.name);
      await expect(issueLink(page, title)).toBeVisible();
      await expect(issueLink(page, unrelated)).toBeHidden();
      await switchIssueLayout(page, "issueListView");
      const removeReviewer = page.getByRole("button", {
        name: t("issueFilterPillRemove", { label: `${t("issueFilterFacetAssignee")}: ${user.name}` }),
      });
      await expect(removeReviewer).toBeVisible();
      await expect(issueLink(page, title)).toBeVisible();
      await expect(issueLink(page, unrelated)).toBeHidden();
      await removeReviewer.click();
      await expect(issueLink(page, unrelated)).toBeVisible();
      await issuePage.goto(`/${owner.slug}/reviews`);
      const queue = issuePage.getByRole("list", { name: t("myReviews"), exact: true });
      await expect(issueLink(queue, title)).toBeVisible();
      await expect(queue.getByText(t("myReviewsSubmittedBy", { name: agentName }), { exact: true })).toBeVisible();
      await logs.close();
      await issuePage.close();
    });

    async function openRunIssue(title: string) {
      await page.goto(boardPath);
      const issue = await createIssue(page, title, { status: "in_progress", assignee });
      await issueLink(page, title).click();
      return issue;
    }

    await test.step("Stop a running agent and wait for the fake Pi group to exit", async () => {
      const issue = await openRunIssue("[e2e:cancel] Stop this run");
      const run = await waitForRun(page, owner.id, issue.id, 1, "running");
      await page.getByRole("region", { name: t("issueActivityHeading"), exact: true })
        .getByRole("link", { name: t("runViewLogs"), exact: true }).click();
      // The log selects the latest step (the tool call); the streamed reply is the step before it.
      await page.getByRole("list", { name: t("runSteps"), exact: true })
        .getByRole("button", { name: new RegExp(`^${t("runStepReply")}`, "u") }).click();
      await expect(page.getByText(/^Waiting for cancellation/u)).toBeVisible();
      await button(page, "runStop").click();
      await expect(page.getByText(t("runCancelled"), { exact: true })).toBeVisible();
      await expectPiTerminated(daemon, run);
    });

    await test.step("Retry a transient failure once and roll back the issue to todo", async () => {
      const issue = await openRunIssue("[e2e:retry] Retry a transient failure");
      const first = await waitForRun(page, owner.id, issue.id, 1, "running");
      await expect(status(page)).toHaveText(t("statusInProgress"));
      await releasePi(daemon, first.id, "finish");
      expect(await waitForRun(page, owner.id, issue.id, 1, "failed")).toMatchObject({ failure_kind: "transient" });
      const second = await waitForRun(page, owner.id, issue.id, 2, "running");
      expect(second.retry_of_run_id).toBe(first.id);
      await expect(status(page)).toHaveText(t("statusInProgress"));
      await releasePi(daemon, second.id, "finish");
      expect(await waitForRun(page, owner.id, issue.id, 2, "failed")).toMatchObject({ failure_kind: "transient" });
      const activity = page.getByRole("region", { name: t("issueActivityHeading"), exact: true });
      for (const attempt of [1, 2]) {
        const row = activity.getByRole("listitem").filter({ hasText: t("runAttempt", { number: attempt }) });
        await expect(row.getByText(t("runFailed"), { exact: true })).toBeVisible();
      }
      await expect(status(page)).toHaveText(t("statusTodo"));
      await expect(page.getByText(t("runFailedRollback", { to: t("statusTodo") }), { exact: true })).toBeVisible();
      expect(await issueRuns(page, owner.id, issue.id)).toHaveLength(2);
    });

    await test.step("Archive the agent with running and queued work and preserve its history", async () => {
      const active = await openRunIssue("[e2e:cancel] Running during archive");
      const run = await waitForRun(page, owner.id, active.id, 1, "running");
      await expect.poll(() => existsSync(join(daemon.markers, `${run.id}-pid`))).toBe(true);
      await page.goto(boardPath);
      const queued = await createIssue(page, "[e2e:cancel] Queued during archive", { status: "in_progress", assignee });
      await waitForRun(page, owner.id, queued.id, 1, "queued");
      await page.goto(agentUrl);
      await button(page, "moreActions").click();
      await page.getByRole("menuitem", { name: t("agentArchive"), exact: true }).click();
      await button(dialog(page, "agentConfirmArchive"), "agentConfirmArchive").click();
      await button(page, "moreActions").click();
      await expect(page.getByRole("menuitem", { name: t("agentRestore"), exact: true })).toBeVisible();
      await waitForRun(page, owner.id, active.id, 1, "cancelled");
      await waitForRun(page, owner.id, queued.id, 1, "cancelled");
      await expectPiTerminated(daemon, run);

      await page.goto(`/${owner.slug}/issues/${queued.identifier}`);
      const archivedName = t("agentArchivedName", { name: agentName });
      await expect(button(page, "issueAssignee")).toHaveText(archivedName);
      await expect(page.getByRole("region", { name: t("issueActivityHeading"), exact: true })
        .getByText(archivedName, { exact: true })).toBeVisible();
      await page.goto(boardPath);
      await button(page, "issueNew").click();
      const createDialog = dialog(page, "issueNew");
      await button(createDialog, "issueAssignee").click();
      const assigneeMenu = createDialog.getByRole("menu", { name: t("issueAssignee"), exact: true });
      await expect(assigneeMenu.locator('[data-menu-item-id^="member:"]').first()).toBeVisible();
      await expect(assigneeMenu.locator(`[data-menu-item-id="${assignee}"]`)).toHaveCount(0);
    });
  });
});
