import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { observeRealtime } from "./support/realtime";
import { workspace, write } from "./support/work";

async function agent(page: Page, workspaceId: string, name: string, runtimeId?: string) {
  const response = await write(page, "POST", "/api/agents", workspaceId, { name, runtime_id: runtimeId });
  expect(response.status()).toBe(201);
  return (await response.json() as { id: string }).id;
}

async function issue(page: Page, workspaceId: string, title: string, agentId?: string, dependsOn?: string[]) {
  const response = await write(page, "POST", "/api/issues", workspaceId, {
    title, status_key: "todo", depends_on: dependsOn,
    assignee: agentId ? { type: "agent", id: agentId } : undefined,
  });
  expect(response.status()).toBe(201);
  return response.json() as Promise<{ id: string; identifier: string }>;
}

test("held and offline run reasons recur in the composer, timeline and run detail", async ({ page }) => {
  const owner = await workspace(page);
  const agentId = await agent(page, owner.id, "Offline reviewer");
  const blocker = await issue(page, owner.id, "Prerequisite");
  const task = await issue(page, owner.id, "Held assignment", agentId, [blocker.identifier]);
  const socket = await observeRealtime(page);
  await page.goto(`/${owner.slug}/issues/${task.identifier}`);
  await socket.connected();

  await expect(page.getByText(t("issueCurrentRun"), { exact: true })).toBeVisible();
  await expect(page.getByText(t("runWaitPrerequisites"), { exact: true })).toBeVisible();
  const option = page.getByLabel(t("issueAssignee"), { exact: true }).locator(`option[value="agent:${agentId}"]`);
  await expect(option).toHaveText(`Offline reviewer · ${t("workloadOffline")}`);

  const done = await write(page, "PATCH", `/api/issues/${blocker.id}`, owner.id, { status_key: "done" });
  expect(done.status()).toBe(200);
  await expect(page.getByText(t("runWaitPrerequisites"), { exact: true })).toHaveCount(0);
  await expect(page.getByText(t("runWaitRuntimeOffline"), { exact: true })).toHaveCount(2);
  await expect(option).toHaveText(`Offline reviewer · ${t("workloadOffline")} · ${t("workloadQueued", { count: 1 })}`);
  await page.getByRole("link", { name: t("runViewLogs"), exact: true }).click();
  await expect(page.getByRole("heading", { name: t("runDetail"), exact: true })).toBeVisible();
  await expect(page.getByText(t("runWaitRuntimeOffline"), { exact: true })).toBeVisible();
});

test("issue usage refreshes after a fake CLI run and shows missing costs per run", async ({ page }) => {
  const owner = await workspace(page);
  await withDaemon(page, owner.id, async daemon => {
    const agentId = await agent(page, owner.id, "Usage executor", daemon.runtimeId);
    const offlineId = await agent(page, owner.id, "Unused executor");
    const task = await issue(page, owner.id, "[e2e:usage] Measure a task", agentId);
    const socket = await observeRealtime(page);
    await page.goto(`/${owner.slug}/issues/${task.identifier}`);
    await socket.connected();

    const section = page.getByRole("region", { name: t("issueUsageHeading"), exact: true });
    await expect(section.locator(":scope > dl").getByText("$0.0012", { exact: true })).toBeVisible();

    // A second, unbound executor queues a run with no usage while the page stays open.
    const response = await write(page, "PATCH", `/api/issues/${task.id}`, owner.id, {
      assignee: { type: "agent", id: offlineId },
    });
    expect(response.status()).toBe(200);
    await expect(section.getByText(t("issueUsageRunCounts", { runs: "2", retries: "0", agents: "2" }))).toBeVisible();
    await expect(section.getByText(t("runUsagePartialCost", { cost: "$0.0012" }), { exact: true })).toBeVisible();
    await expect(section.getByText(t("issueUsageMissingCost", { count: "1" }), { exact: true })).toBeVisible();

    await section.getByText(t("usageByAgent"), { exact: true }).click();
    await expect(section.getByText("Usage executor", { exact: true })).toBeVisible();
    await expect(section.getByText("Unused executor", { exact: true })).toBeVisible();
    await expect(section.getByText(t("runUnknown"), { exact: true })).toBeVisible();
  });
});
