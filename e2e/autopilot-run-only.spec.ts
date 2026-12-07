import crypto from "node:crypto";
import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

test("run-only autopilot runs in a dedicated chat, queues overlapping fires, notifies unread, and supports mode switch", async ({ page }) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);
  const headers = { "X-Workspace-ID": owner.id };

  const tokenRes = await write(page, "POST", "/api/tokens", owner.id, { name: "autopilot-run-only-daemon" });
  expect(tokenRes.status()).toBe(201);
  const { token } = await tokenRes.json() as { token: string };
  const daemonHeaders = { ...headers, Authorization: `Bearer ${token}` };

  const registerRes = await page.request.post("/api/daemon/register", {
    headers: daemonHeaders,
    data: {
      machine_id: "e2e-autopilot-run-only-host",
      machine_name: "e2e-run-only-host",
      boot_id: crypto.randomUUID(),
      daemon_secret: crypto.randomUUID(),
      runtimes: [{ cli_kind: "codex", cli_version: "1.0.0", max_concurrency: 2 }],
    },
  });
  expect(registerRes.status(), await registerRes.text()).toBe(200);
  const { runtimes: [runtime] } = await registerRes.json() as { runtimes: { id: string; generation: number }[] };
  if (!runtime) throw new Error("Runtime missing from daemon registration");
  const daemon = { runtime_id: runtime.id, generation: runtime.generation };

  const agentRes = await write(page, "POST", "/api/agents", owner.id, {
    name: "Ops Analyst",
    runtime_id: runtime.id,
    description: "Automated operations analyst",
  });
  expect(agentRes.status(), await agentRes.text()).toBe(201);
  const agentPayload = await agentRes.json() as { id?: string; agent?: { id: string } };
  const agentId = agentPayload.agent?.id ?? agentPayload.id;
  if (!agentId) throw new Error("Agent ID missing from creation response");

  // 1. Create a run-only autopilot via Settings -> Autopilots UI.
  await page.goto(`/${owner.slug}/settings/autopilots`);
  await expect(page.getByRole("heading", { name: t("settingsAutopilots"), level: 1 })).toBeVisible();
  await page.getByRole("button", { name: t("autopilotCreateButton") }).first().click();

  const createDialog = page.getByRole("dialog", { name: t("autopilotDialogTitle") });
  await createDialog.getByRole("group", { name: t("autopilotExecutionModeLabel") })
    .getByRole("button", { name: t("autopilotExecutionModeRunOnly"), exact: true })
    .click();
  await expect(createDialog.getByLabel(t("autopilotTitleTemplateLabel"))).toHaveCount(0);

  await createDialog.getByLabel(t("autopilotNameLabel")).fill("Daily Ops Digest");
  await createDialog.getByLabel(t("autopilotRunOnlyAgentLabel")).selectOption(`agent:${agentId}`);
  await createDialog.getByLabel(t("autopilotPromptTemplateLabel"))
    .fill("Summarize open blockers for {{autopilot.name}}");

  const createdPromise = page.waitForResponse(
    res => new URL(res.url()).pathname === "/api/autopilots" && res.request().method() === "POST",
  );
  await createDialog.getByRole("button", { name: t("autopilotCreateSubmit"), exact: true }).click();
  const createdRes = await createdPromise;
  expect(createdRes.status()).toBe(201);
  const createdAp = await createdRes.json() as { id: string; execution_mode: string };
  expect(createdAp.execution_mode).toBe("run_only");
  await expect(createDialog).toBeHidden();

  const row = page.getByRole("list", { name: t("settingsAutopilots") })
    .getByRole("listitem")
    .filter({ hasText: "Daily Ops Digest" });
  await expect(row).toBeVisible();
  await expect(row.getByText(t("autopilotExecutionModeRunOnly"), { exact: true })).toBeVisible();

  // 2. Trigger run-only autopilot via UI and confirm dedicated chat creation with zero board issues.
  const triggerPromise = page.waitForResponse(
    res => new URL(res.url()).pathname === `/api/autopilots/${createdAp.id}/trigger` && res.request().method() === "POST",
  );
  await row.getByRole("button", { name: t("autopilotRunNowNamed", { name: "Daily Ops Digest" }) }).click();
  const triggerRes = await triggerPromise;
  expect(triggerRes.status()).toBe(201);
  const firstFire = await triggerRes.json() as { chat_id?: string; run_id?: string; issue_id?: string };
  expect(firstFire.chat_id).toBeTruthy();
  expect(firstFire.run_id).toBeTruthy();
  expect(firstFire.issue_id).toBeFalsy();
  const chatId = firstFire.chat_id!;

  await expect(row.getByRole("status")).toContainText(t("autopilotTriggeredChat"));

  const issuesAfterFire = await (await page.request.get("/api/issues", { headers })).json() as { issues: unknown[] };
  expect(issuesAfterFire.issues).toHaveLength(0);

  // 3. Expand run history and follow the chat link into the dedicated private chat.
  await row.getByRole("button", { name: t("autopilotRunsNamed", { name: "Daily Ops Digest" }) }).click();
  const chatLink = row.getByRole("link", { name: t("autopilotRunOpenChat"), exact: true });
  await expect(chatLink).toBeVisible();
  await expect(chatLink).toHaveAttribute("href", `/${owner.slug}/chats/${chatId}`);
  await chatLink.click();
  await page.waitForURL(new RegExp(`/${owner.slug}/chats/${chatId}$`), { timeout: 15_000 });

  await expect(page.getByRole("heading", { name: "Daily Ops Digest" }).first()).toBeVisible();
  // Before the daemon claims, the turn waits in the queue above the composer and not yet in the conversation.
  const transcript = page.getByRole("region", { name: t("chatMessagesLabel") });
  const firstQueue = page.getByRole("region", { name: t("chatQueuedCount", { count: 1 }) });
  await expect(firstQueue.getByText(t("chatQueuedAutopilot"), { exact: true })).toBeVisible();
  await expect(firstQueue.getByText(/Summarize open blockers for Daily Ops Digest/u)).toBeVisible();
  await expect(transcript.getByText("Summarize open blockers for Daily Ops Digest")).toHaveCount(0);

  // 4. Daemon claims and starts turn 1; overlapping fire queues in the same chat instead of running in parallel.
  const claim1Res = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
  expect(claim1Res.status(), await claim1Res.text()).toBe(200);
  const claim1 = await claim1Res.json() as { run: { id: string; trigger_kind: string; chat_id?: string } };
  expect(claim1.run.id).toBe(firstFire.run_id);
  expect(claim1.run.trigger_kind).toBe("autopilot");
  expect(claim1.run.chat_id).toBe(chatId);

  const start1Res = await page.request.post(`/api/daemon/runs/${claim1.run.id}/start`, {
    headers: daemonHeaders,
    data: daemon,
  });
  expect(start1Res.ok(), await start1Res.text()).toBe(true);
  // Once its turn starts the message joins the conversation with its automated attribution.
  await expect(transcript.getByText(t("chatMessageAutopilot"), { exact: true })).toBeVisible();
  await expect(transcript.getByText("Summarize open blockers for Daily Ops Digest")).toBeVisible();

  const secondFireRes = await write(page, "POST", `/api/autopilots/${createdAp.id}/trigger`, owner.id, {});
  expect(secondFireRes.status(), await secondFireRes.text()).toBe(201);
  const secondFire = await secondFireRes.json() as { chat_id?: string; run_id?: string };
  expect(secondFire.chat_id).toBe(chatId);
  expect(secondFire.run_id).toBeTruthy();
  expect(secondFire.run_id).not.toBe(firstFire.run_id);

  // Even with max_concurrency=2, the second turn in the same chat cannot be claimed in parallel.
  const parallelClaim = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
  expect(parallelClaim.status()).toBe(204);

  // Queued autopilot turn appears in the chat queue with the autopilot badge and Edit disabled.
  const queueRegion = page.getByRole("region", { name: t("chatQueuedCount", { count: 1 }) });
  await expect(queueRegion).toBeVisible({ timeout: 10_000 });
  await expect(queueRegion.getByText(t("chatQueuedAutopilot"), { exact: true })).toBeVisible();
  await expect(queueRegion.getByRole("button", { name: t("chatQueuedEditLabel") })).toBeDisabled();

  // Finish turn 1 and verify assistant reply appears in the dedicated chat.
  const finish1Res = await page.request.post(`/api/daemon/runs/${claim1.run.id}/finish`, {
    headers: daemonHeaders,
    data: { ...daemon, outcome: "completed", final_text: "All services healthy on pass 1." },
  });
  expect(finish1Res.ok(), await finish1Res.text()).toBe(true);
  await expect(transcript.getByText("All services healthy on pass 1.")).toBeVisible({ timeout: 10_000 });

  // 5. Navigate away before finishing turn 2 so the creator's chat unread count increments.
  await page.goto(`/${owner.slug}/settings/autopilots`);
  await expect(page.getByRole("heading", { name: t("settingsAutopilots"), level: 1 })).toBeVisible();

  const claim2Res = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
  expect(claim2Res.status(), await claim2Res.text()).toBe(200);
  const claim2 = await claim2Res.json() as { run: { id: string; trigger_kind: string; chat_id?: string } };
  expect(claim2.run.id).toBe(secondFire.run_id);
  expect(claim2.run.trigger_kind).toBe("autopilot");
  expect(claim2.run.chat_id).toBe(chatId);

  expect((await page.request.post(`/api/daemon/runs/${claim2.run.id}/start`, {
    headers: daemonHeaders,
    data: daemon,
  })).ok()).toBe(true);
  expect((await page.request.post(`/api/daemon/runs/${claim2.run.id}/finish`, {
    headers: daemonHeaders,
    data: { ...daemon, outcome: "completed", final_text: "Second pass confirmed." },
  })).ok()).toBe(true);

  await expect.poll(async () => {
    const summaryRes = await page.request.get("/api/chats/summary", { headers });
    expect(summaryRes.status()).toBe(200);
    const summary = await summaryRes.json() as { unread_count: number };
    return summary.unread_count;
  }, { timeout: 10_000 }).toBeGreaterThanOrEqual(1);

  // 6. Switch execution mode from run_only to create_issue via the Edit dialog.
  const updatedRow = page.getByRole("list", { name: t("settingsAutopilots") })
    .getByRole("listitem")
    .filter({ hasText: "Daily Ops Digest" });
  await updatedRow.getByRole("button", { name: t("autopilotEditNamed", { name: "Daily Ops Digest" }) }).click();

  const editDialog = page.getByRole("dialog", { name: t("autopilotEditDialogTitle") });
  await editDialog.getByRole("group", { name: t("autopilotExecutionModeLabel") })
    .getByRole("button", { name: t("autopilotExecutionModeCreateIssue"), exact: true })
    .click();
  await editDialog.getByLabel(t("autopilotTitleTemplateLabel")).fill("Ops Digest {{date}}");
  await editDialog.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(editDialog).toBeHidden();

  await expect(updatedRow.getByText(t("autopilotExecutionModeCreateIssue"), { exact: true })).toBeVisible();
});
