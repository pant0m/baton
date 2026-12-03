import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { expect, test as base, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withMultiCLIDaemon, type MultiCLITestDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { createIssue, workspace, write } from "./support/work";

type Owner = Awaited<ReturnType<typeof workspace>>;
type Agent = { id: string; name: string };
type Run = { id: string; status: string; steerable: boolean; trigger_kind: string };

const test = base.extend<{ stack: { owner: Owner; daemon: MultiCLITestDaemon } }>({
  stack: async ({ page, context }, use) => {
    await context.route(url => url.origin !== webUrl, route => route.abort());
    const owner = await workspace(page);
    await withMultiCLIDaemon(page, owner.id, daemon => use({ owner, daemon }));
  },
});

test.describe.configure({ timeout: 90_000 });
test.use({ actionTimeout: 10_000 });

async function createAgent(page: Page, workspaceId: string, runtimeId: string, name: string) {
  const response = await write(page, "POST", "/api/agents", workspaceId, {
    name, runtime_id: runtimeId, instructions: "Review the release work.", max_concurrency: 1,
  });
  expect(response.status()).toBe(201);
  const agent: Agent = await response.json();
  return agent;
}

async function issueRuns(page: Page, workspaceId: string, issueId: string) {
  const path = `/api/issues/${issueId}/runs`;
  const response = await page.request.get(path, { headers: { "X-Workspace-ID": workspaceId } });
  expect(response.status(), path).toBe(200);
  const { runs } = await response.json() as { runs: Run[] };
  return runs;
}

async function runningRun(page: Page, workspaceId: string, issueId: string) {
  let run: Run | undefined;
  await expect.poll(async () => {
    run = (await issueRuns(page, workspaceId, issueId)).find(row => row.status === "running");
    return run?.id;
  }, { timeout: 15_000 }).toBeDefined();
  return run!;
}

// Writes the mention as text so the test does not depend on what the picker shows beside each agent.
async function mention(page: Page, agent: Agent, text: string) {
  await page.getByLabel(t("issueCommentBody"), { exact: true }).fill(`${text} [@${agent.name}](mention://agent/${agent.id})`);
  await page.getByRole("button", { name: t("issueSend"), exact: true }).click();
}

// The fake CLIs stay inside a turn whose triggering comment says "Hold engine reply" until this marker exists.
function release(daemon: MultiCLITestDaemon, runId: string) {
  return writeFile(join(daemon.markers, `${runId}-finish`), "");
}

test("a comment joins a running Claude Code run once the CLI takes it up", async ({ page, stack }) => {
  const { owner, daemon } = stack;
  const agent = await createAgent(page, owner.id, daemon.runtimes.claude, "Claude Code reviewer");
  const issue = await createIssue(page, "[e2e:steer] Review with Claude Code", { status: "todo", assignee: "none" });
  await page.goto(`/${owner.slug}/issues/${issue.identifier}`);

  await mention(page, agent, "Hold engine reply");
  await expect(page.getByRole("article").filter({ hasText: "Hold engine reply" })).toBeVisible();
  let first: Run | undefined;
  await expect.poll(async () => {
    first = (await issueRuns(page, owner.id, issue.id)).find(row => row.status === "running" && row.steerable);
    return first?.id;
  }, { timeout: 15_000 }).toBeDefined();

  await mention(page, agent, "Use the new summary");
  const dialog = page.getByRole("dialog", { name: t("busyRunTitle"), exact: true });
  const group = dialog.getByRole("group", { name: agent.name, exact: true });
  await expect(group.getByText(t("busyRunSteerable"), { exact: true })).toBeVisible();
  await expect(group.getByRole("radio", { name: t("busyRunQueue"), exact: true })).toBeEnabled();
  await group.getByRole("radio", { name: t("busyRunSteer"), exact: true }).check();
  await dialog.getByRole("button", { name: t("busyRunConfirm"), exact: true }).click();
  await expect(dialog).toBeHidden();
  const comment = page.getByRole("article").filter({ hasText: "Use the new summary" });
  await expect(comment.getByText(t("commentSteeredTo", { name: agent.name }), { exact: true })).toBeVisible();
  await expect(comment.getByText(t("commentSteerRead", { name: agent.name }), { exact: true })).toBeVisible();

  await test.step("The input shows as delivered only because the CLI replayed it", async () => {
    await page.goto(`/${owner.slug}/runs/${first!.id}`);
    const input = page.getByRole("listitem").filter({ hasText: "Use the new summary" });
    await expect(input.getByText(t("runInputDelivered"), { exact: true })).toBeVisible();
    await expect(page.getByText(/Steered:.*Use the new summary/su).first()).toBeVisible();
  });

  // The input was handled inside the first run, so no second run exists for it.
  await release(daemon, first!.id);
  await expect.poll(() => issueRuns(page, owner.id, issue.id), { timeout: 15_000 })
    .toMatchObject([{ id: first!.id, status: "completed" }]);
});

test("a single-shot engine explains why a comment cannot join its run and takes it in the next turn", async ({ page, stack }) => {
  const { owner, daemon } = stack;
  const agent = await createAgent(page, owner.id, daemon.runtimes.codex, "Codex implementer");
  const issue = await createIssue(page, "[e2e:steer] Implement with Codex", { status: "todo", assignee: "none" });
  await page.goto(`/${owner.slug}/issues/${issue.identifier}`);

  await mention(page, agent, "Hold engine reply");
  await expect(page.getByRole("article").filter({ hasText: "Hold engine reply" })).toBeVisible();
  const first = await runningRun(page, owner.id, issue.id);
  expect(first.steerable).toBe(false);

  await mention(page, agent, "Check the changelog next");
  const dialog = page.getByRole("dialog", { name: t("busyRunTitle"), exact: true });
  const group = dialog.getByRole("group", { name: agent.name, exact: true });
  await expect(group.getByText(t("busyRunEngineNotSteerable"), { exact: true })).toBeVisible();
  await expect(group.getByText(t("busyRunNotSteerable"), { exact: true })).toBeHidden();
  await expect(group.getByRole("radio", { name: t("busyRunSteer"), exact: true })).toBeDisabled();
  await group.getByRole("radio", { name: "下一轮处理", exact: true }).check();
  await dialog.getByRole("button", { name: t("busyRunConfirm"), exact: true }).click();
  await expect(dialog).toBeHidden();
  const comment = page.getByRole("article").filter({ hasText: "Check the changelog next" });
  await expect(comment).toBeVisible();
  await expect(comment.getByText(t("commentSteeredTo", { name: agent.name }), { exact: true })).toHaveCount(0);

  await expect.poll(() => issueRuns(page, owner.id, issue.id), { timeout: 15_000 }).toMatchObject([
    { status: "queued", trigger_kind: "followup" },
    { id: first.id, status: "running" },
  ]);
  await release(daemon, first.id);
  await expect.poll(() => issueRuns(page, owner.id, issue.id), { timeout: 20_000 }).toMatchObject([
    { status: "completed", trigger_kind: "followup" },
    { id: first.id, status: "completed" },
  ]);
});
