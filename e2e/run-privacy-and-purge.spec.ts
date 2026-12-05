import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { joinAsMember } from "./support/member";
import { webUrl } from "./support/ports";
import { createIssue, workspace, write } from "./support/work";

// Set by the fake Pi's privacy scenario in the tool call's input and output.
const inputMarker = "e2e-privacy.env";
const outputMarker = "e2e-tool-output-marker";

type Run = { id: string; status: string; failure_message?: string; transcript_purged_at?: string | null };

async function readJSON<T>(page: Page, path: string, workspaceId: string) {
  const response = await page.request.get(path, { headers: { "X-Workspace-ID": workspaceId } });
  expect(response.status(), path).toBe(200);
  return { body: await response.text(), json: await response.json() as T };
}

function toolStep(page: Page) {
  return page.getByRole("list", { name: t("runSteps"), exact: true }).getByRole("button", { name: /read_settings/u });
}

test("a restricted agent's tool details stay with its readers, and an owner purges a finished run's transcript", async ({ page, context, browser }) => {
  test.setTimeout(120_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await withDaemon(page, owner.id, async daemon => {
    const agent = await test.step("Create an agent whose tool details only its creator and admins read", async () => {
      const response = await write(page, "POST", "/api/agents", owner.id, {
        name: "Settings reader", runtime_id: daemon.runtimeId, model: "baton-e2e/fake-pi-1.6.1",
        tool_details_visibility: "restricted",
      });
      expect(response.status()).toBe(201);
      const created = await response.json() as { id: string; tool_details_visibility: string };
      expect(created.tool_details_visibility).toBe("restricted");
      await page.goto(`/${owner.slug}/agents/${created.id}`);
      await page.getByRole("button", { name: t("agentMoreActions"), exact: true }).click();
      await page.getByRole("menuitem", { name: t("agentRuntimeSettings"), exact: true }).click();
      const settings = page.getByRole("dialog", { name: t("agentSettingsDialogLabel"), exact: true });
      await expect(settings.getByLabel(t("agentToolDetailsVisibility"), { exact: true })).toHaveValue("restricted");
      await page.keyboard.press("Escape");
      await expect(settings).toBeHidden();
      return created;
    });

    const run = await test.step("Run an issue whose tool call reads a settings file", async () => {
      await page.goto(`/${owner.slug}/issues`);
      const issue = await createIssue(page, "[e2e:privacy] Read the deploy settings", {
        status: "in_progress", assignee: `agent:${agent.id}`,
      });
      let run: Run | undefined;
      await expect.poll(async () => {
        run = (await readJSON<{ runs: Run[] }>(page, `/api/issues/${issue.id}/runs`, owner.id)).json.runs[0];
        if (run?.status === "failed") throw new Error(`Run failed: ${run.failure_message ?? ""}`);
        return run?.status;
      }, { timeout: 30_000 }).toBe("completed");
      return run!;
    });

    await test.step("The owner reads the call's input and output", async () => {
      const events = await readJSON(page, `/api/runs/${run.id}/events`, owner.id);
      expect(events.body).toContain(inputMarker);
      expect(events.body).toContain(outputMarker);
      await page.goto(`/${owner.slug}/runs/${run.id}`);
      await toolStep(page).click();
      await expect(page.getByText(outputMarker).first()).toBeVisible();
    });

    const memberContext = await browser.newContext();
    try {
      await memberContext.route(url => url.origin !== webUrl, route => route.abort());
      const reader = await memberContext.newPage();
      await joinAsMember(reader, owner);

      await test.step("A member sees which tool ran but not its input or output", async () => {
        const events = await readJSON(reader, `/api/runs/${run.id}/events`, owner.id);
        expect(events.body).not.toContain(inputMarker);
        expect(events.body).not.toContain(outputMarker);
        expect(events.body).toContain('"redacted":true');
        await reader.goto(`/${owner.slug}/runs/${run.id}`);
        await toolStep(reader).click();
        await expect(reader.getByText(t("runToolDetailsHidden"), { exact: true })).toBeVisible();
        const text = await reader.locator("body").textContent() ?? "";
        expect(text).not.toContain(inputMarker);
        expect(text).not.toContain(outputMarker);
        const exported = await reader.request.get(`/api/runs/${run.id}/export?format=html`, { headers: { "X-Workspace-ID": owner.id } });
        expect(exported.status()).toBe(200);
        expect(await exported.text()).not.toContain(outputMarker);
      });

      await test.step("A member cannot purge the transcript", async () => {
        await expect(reader.getByRole("button", { name: t("runPurgeTranscript"), exact: true })).toHaveCount(0);
        const refused = await write(reader, "POST", `/api/runs/${run.id}/purge-transcript`, owner.id);
        expect(refused.status()).toBe(403);
      });
    } finally {
      await memberContext.close();
    }

    await test.step("The owner purges the transcript; status, timing and usage stay", async () => {
      await page.goto(`/${owner.slug}/runs/${run.id}`);
      await expect(toolStep(page)).toBeVisible();
      await page.getByRole("button", { name: t("runPurgeTranscript"), exact: true }).click();
      const confirm = page.getByRole("dialog", { name: t("runPurgeTranscript"), exact: true });
      await expect(confirm.getByText(t("runPurgeTranscriptConfirm"), { exact: true })).toBeVisible();
      await confirm.getByRole("button", { name: t("runPurgeTranscript"), exact: true }).click();
      await expect(confirm).toBeHidden();
      await expect(page.getByText(t("runTranscriptPurgedNotice"), { exact: true })).toBeVisible();
      await expect(page.getByText(t("runLogsEmpty"), { exact: true })).toBeVisible();
      await expect(page.getByRole("button", { name: t("runPurgeTranscript"), exact: true })).toHaveCount(0);
      await expect(page.getByText(t("runCompleted"), { exact: true }).first()).toBeVisible();

      const purged = (await readJSON<Run>(page, `/api/runs/${run.id}`, owner.id)).json;
      expect(purged.status).toBe("completed");
      expect(purged.transcript_purged_at).toBeTruthy();
      expect((await readJSON<{ events: unknown[] }>(page, `/api/runs/${run.id}/events`, owner.id)).json.events).toEqual([]);
      const usage = (await readJSON<{ usage: { total_tokens: number }[] }>(page, `/api/runs/${run.id}/usage`, owner.id)).json.usage;
      expect(usage.reduce((total, row) => total + row.total_tokens, 0)).toBeGreaterThan(0);
    });
  });
});
