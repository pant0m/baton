import { access } from "node:fs/promises";
import { join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { paths } from "../packages/core/paths";
import { t } from "../packages/views/i18n";
import { withGrokDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { createIssue, workspace, write } from "./support/work";

type Run = { id: string; status: string; runtime_id: string; failure_message?: string };

async function get<T>(page: Page, workspaceId: string, url: string): Promise<T> {
  const response = await page.request.get(url, { headers: { "X-Workspace-ID": workspaceId } });
  expect(response.status(), url).toBe(200);
  return response.json() as Promise<T>;
}

test("Grok registers, discovers models, signs a delivery, shows usage, and cancels", async ({ page, context }) => {
  test.setTimeout(90_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  await withGrokDaemon(page, owner.id, async daemon => {
    await page.goto(paths.runtimes(owner.slug));
    const row = page.getByRole("row").filter({ hasText: daemon.machineName });
    await expect(row.getByRole("cell", { name: "grok 1.0.92" }).getByText("Grok", { exact: true })).toBeVisible();

    const runtimePath = `/api/runtimes/${daemon.runtimeId}`;
    const models = await get<{ default_model: string; models: { id: string }[] }>(page, owner.id, runtimePath + "/models");
    expect(models.default_model).toBe("grok-4.7-build-fast");
    expect(models.models.map(model => model.id)).toContain("grok-4.7");
    const providers = await get<{ providers: unknown[] }>(page, owner.id, runtimePath + "/providers");
    expect(providers.providers).toEqual([expect.objectContaining({ provider: "xai", status: "ready", model_count: 2 })]);

    const response = await write(page, "POST", "/api/agents", owner.id, {
      name: "Grok reviewer", runtime_id: daemon.runtimeId, model: "grok-4.7", max_concurrency: 1,
    });
    expect(response.status()).toBe(201);
    const { id: agentId } = await response.json() as { id: string };
    await page.goto(paths.agent(owner.slug, agentId));
    await expect(page.locator("main").getByText("Grok", { exact: true }).first()).toBeVisible();

    async function waitForRun(issueId: string, status: string) {
      let run: Run | undefined;
      await expect.poll(async () => {
        run = (await get<{ runs: Run[] }>(page, owner.id, `/api/issues/${issueId}/runs`)).runs[0];
        if (run?.status === "failed") throw new Error(run.failure_message ?? "Grok run failed");
        return run?.status;
      }, { timeout: 30_000 }).toBe(status);
      expect(run!.runtime_id).toBe(daemon.runtimeId);
      return run!;
    }

    await page.goto(paths.issues(owner.slug));
    const issue = await createIssue(page, "Review the release notes", { status: "in_progress", assignee: `agent:${agentId}` });
    const completed = await waitForRun(issue.id, "completed");
    const log = await get<{ events: { kind: string; payload: unknown }[] }>(page, owner.id, `/api/runs/${completed.id}/events`);
    expect(log.events).toContainEqual(expect.objectContaining({
      kind: "other", payload: expect.objectContaining({ type: "future_cli_event" }),
    }));
    const body = `Grok delivered ${issue.identifier}.`;
    const comments = await get<{ comments: unknown[] }>(page, owner.id, `/api/issues/${issue.id}/comments`);
    expect(comments.comments).toContainEqual(expect.objectContaining({
      body, author: expect.objectContaining({ type: "agent", id: agentId }),
    }));

    await page.goto(paths.run(owner.slug, completed.id));
    const header = page.locator("header").filter({ has: page.getByRole("heading", { name: t("runDetail"), exact: true }) });
    const total = (key: "runUsageTotal" | "runUsageReportedCost") => header.locator("dl > div")
      .filter({ has: page.getByText(t(key), { exact: true }) }).locator("dd");
    await expect(total("runUsageTotal")).toHaveText("20");
    await expect(total("runUsageReportedCost")).toHaveText(t("runUnknown"));
    const steps = page.getByRole("list", { name: t("runSteps"), exact: true });
    await expect(steps.getByRole("button", { name: /run_terminal_command/u })).toHaveCount(1);
    const stepType = page.getByRole("combobox", { name: t("runStepType"), exact: true });
    await stepType.selectOption("tool");
    await expect(page.getByText(body, { exact: true })).toBeVisible();
    await stepType.selectOption("text");
    await expect(page.getByText(`Grok completed ${issue.identifier}.`, { exact: true })).toBeVisible();

    await page.goto(paths.issues(owner.slug));
    const held = await createIssue(page, "Hold this Grok run", { status: "in_progress", assignee: `agent:${agentId}` });
    const running = await waitForRun(held.id, "running");
    const marker = (phase: string) => join(daemon.markers, `grok-${running.id}-${phase}`);
    const exists = (path: string) => access(path).then(() => true, () => false);
    await expect.poll(() => exists(marker("ready"))).toBe(true);
    expect((await write(page, "POST", `/api/runs/${running.id}/cancel`, owner.id, {})).ok()).toBeTruthy();
    await expect.poll(() => exists(marker("cancelled"))).toBe(true);
    await waitForRun(held.id, "cancelled");
  });
});

test("a Grok run with a model the CLI does not list fails at once and says why", async ({ page, context }) => {
  test.setTimeout(60_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  await withGrokDaemon(page, owner.id, async daemon => {
    const response = await write(page, "POST", "/api/agents", owner.id, {
      name: "Grok on a missing model", runtime_id: daemon.runtimeId, model: "grok-9-missing", max_concurrency: 1,
    });
    expect(response.status()).toBe(201);
    const { id: agentId } = await response.json() as { id: string };

    await page.goto(paths.issues(owner.slug));
    const started = Date.now();
    const issue = await createIssue(page, "Use the missing model", { status: "in_progress", assignee: `agent:${agentId}` });
    let runs: (Run & { failure_kind?: string })[] = [];
    await expect.poll(async () => {
      runs = (await get<{ runs: (Run & { failure_kind?: string })[] }>(page, owner.id, `/api/issues/${issue.id}/runs`)).runs;
      return runs[0]?.status;
    }, { timeout: 20_000 }).toBe("failed");
    expect(Date.now() - started).toBeLessThan(20_000);
    expect(runs).toHaveLength(1);
    expect(runs[0]).toMatchObject({
      failure_kind: "permanent",
      failure_message: `run failed (model "grok-9-missing" is not available in Grok on ${daemon.machineName})`,
    });

    await page.goto(paths.run(owner.slug, runs[0]!.id));
    await expect(page.getByText(t("runFailedModelUnavailableOn", { model: "grok-9-missing", cli: "Grok", machine: daemon.machineName }), { exact: true }))
      .toBeVisible();
  });
});
