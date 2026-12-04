import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { observeRealtime } from "./support/realtime";
import { chooseIssueProperty, column, issueLink, startDrag, workspace, write } from "./support/work";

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
  const assignee = page.getByRole("button", { name: t("issueAssignee"), exact: true });
  await assignee.click();
  const option = page.getByRole("menuitemradio", { name: /^Offline reviewer/u });
  await expect(option).toContainText(`Offline reviewer · ${t("workloadOffline")}`);

  const done = await write(page, "PATCH", `/api/issues/${blocker.id}`, owner.id, { status_key: "done" });
  expect(done.status()).toBe(200);
  await expect(page.getByText(t("runWaitPrerequisites"), { exact: true })).toHaveCount(0);
  await expect(page.getByText(t("runWaitRuntimeOffline"), { exact: true })).toHaveCount(2);
  await expect(option).toContainText(`Offline reviewer · ${t("workloadOffline")} · ${t("workloadQueued", { count: 1 })}`);
  await page.keyboard.press("Escape");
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

    const logs = page.getByRole("region", { name: t("runLogs"), exact: true });
    const section = logs.getByRole("region", { name: t("issueUsageHeading"), exact: true });
    await expect(section).toHaveCount(0);
    await logs.getByRole("button", { name: t("issueRunUsage"), exact: true }).click();
    await expect(section.locator(":scope > dl").getByText("$0.0012", { exact: true })).toBeVisible();
    const runRows = logs.getByRole("list").first().getByRole("listitem");
    const firstRun = runRows.filter({ hasText: t("issueFirstRun") });
    await expect(firstRun).toContainText(t("runCompleted"));
    await expect(firstRun.getByText("$0.0012", { exact: true })).toBeVisible();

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
    await expect(runRows.first()).toContainText(t("runQueued"));
    await expect(runRows.last()).toContainText(t("issueFirstRun"));
  });
});

test("a waiting backlog issue remains deferred until a member starts it", async ({ page }) => {
  const owner = await workspace(page);
  const agentId = await agent(page, owner.id, "Deferred reviewer");
  const blocker = await issue(page, owner.id, "First approve the brief");
  const created = await write(page, "POST", "/api/issues", owner.id, {
    title: "Review later", status_key: "backlog", depends_on: [blocker.identifier],
    assignee: { type: "agent", id: agentId },
  });
  expect(created.status()).toBe(201);
  const task = await created.json() as { id: string; identifier: string };
  const socket = await observeRealtime(page);
  await page.goto(`/${owner.slug}/issues/${task.identifier}`);
  await socket.connected();
  await chooseIssueProperty(page, "issueStatus", t("statusTodo"));
  const saved = page.waitForResponse(response => new URL(response.url()).pathname === `/api/issues/${task.id}` &&
    response.request().method() === "PATCH");
  await page.getByRole("dialog", { name: t("issueBacklogStartTitle"), exact: true })
    .getByRole("button", { name: t("issueBacklogDefer"), exact: true }).click();
  const moved = await saved;
  expect(moved.status()).toBe(200);
  expect(await moved.json()).toMatchObject({ status_key: "todo", start_deferred: true });
  const start = page.getByRole("button", { name: t("issueStartDeferred"), exact: true });
  await expect(start).toBeVisible();
  const done = await write(page, "PATCH", `/api/issues/${blocker.id}`, owner.id, { status_key: "done" });
  expect(done.status()).toBe(200);
  const logs = page.getByRole("region", { name: t("runLogs"), exact: true });
  await expect(logs.getByText(t("issueRunListEmpty"), { exact: true })).toBeVisible();
  await start.click();
  await expect(start).toHaveCount(0);
  await expect(logs.getByRole("listitem")).toHaveCount(1);
  await expect(logs.getByRole("listitem")).toContainText(t("runQueued"));
});

test("drag and batch moves defer the start while saving the new status", async ({ page }) => {
  const owner = await workspace(page);
  const agentId = await agent(page, owner.id, "Board reviewer");
  async function backlog(title: string) {
    const response = await write(page, "POST", "/api/issues", owner.id, {
      title, status_key: "backlog", assignee: { type: "agent", id: agentId },
    });
    expect(response.status()).toBe(201);
    return response.json() as Promise<{ id: string; identifier: string }>;
  }
  const dragged = await backlog("Review after the drag");
  const batched = await backlog("Review after the batch");
  await page.goto(`/${owner.slug}/issues`);
  const todo = column(page, t("statusTodo"));
  const prompt = page.getByRole("dialog", { name: t("issueBacklogStartTitle"), exact: true });
  const defer = prompt.getByRole("button", { name: t("issueBacklogDefer"), exact: true });
  await startDrag(page, dragged.identifier, todo.getByText(t("issueColumnEmpty"), { exact: true }), 0.5);
  await page.mouse.up();
  await defer.click();
  await expect(issueLink(todo, "Review after the drag")).toBeVisible();

  await page.getByRole("button", { name: t("issueListView"), exact: true }).click();
  await page.getByRole("checkbox", { name: t("batchSelectIssue", { identifier: batched.identifier }), exact: true }).check();
  const toolbar = page.getByRole("toolbar", { name: t("batchToolbarLabel") });
  await toolbar.getByLabel(t("batchActionStatus"), { exact: true }).selectOption("todo");
  await defer.click();
  await expect(toolbar).toBeHidden();
  for (const task of [dragged, batched]) {
    const headers = { "X-Workspace-ID": owner.id };
    const response = await page.request.get(`/api/issues/${task.id}`, { headers });
    expect(await response.json()).toMatchObject({ status_key: "todo", start_deferred: true, assignee: { type: "agent", id: agentId } });
    const runs = await page.request.get(`/api/issues/${task.id}/runs`, { headers });
    expect(await runs.json()).toMatchObject({ runs: [] });
  }
});
