import fs from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withMultiCLIDaemon } from "./support/daemon";
import { workspace, write } from "./support/work";

async function apiWrite<T>(
  page: Page,
  method: "POST" | "PATCH" | "PUT" | "DELETE",
  wsId: string,
  endpoint: string,
  data?: object,
): Promise<T> {
  const res = await write(page, method, endpoint, wsId, data);
  if (!res.ok()) {
    throw new Error(`${method} ${endpoint} -> ${res.status()} ${await res.text()}`);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

async function shot(page: Page, name: string) {
  const dir = process.env.BATON_V110_SHOT_DIR;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(dir, name) });
}

test.use({ viewport: { width: 1440, height: 940 }, deviceScaleFactor: 2 });

test("v1.1 User-Perspective Walkthrough: Multi-Agent Chat Delta Handoff, Peer Ask/Reply Mailbox, and Milestone Checkpoints", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const owner = await workspace(page);

  await withMultiCLIDaemon(page, owner.id, async daemon => {
    // Create two active multi-CLI agents (Codex + Claude Code) and one offline specialist for human-in-the-loop reply.
    const codexAgent = await apiWrite<{ id: string; name: string }>(page, "POST", owner.id, "/api/agents", {
      name: "Backend Codex",
      description: "Core Go and PostgreSQL implementation engineer",
      runtime_id: daemon.runtimes.codex,
    });
    const claudeAgent = await apiWrite<{ id: string; name: string }>(page, "POST", owner.id, "/api/agents", {
      name: "Architect Claude",
      description: "Distributed systems architect and lock-order reviewer",
      runtime_id: daemon.runtimes.claude,
    });
    // Register a second offline workstation runtime so Security Auditor has a bound (offline) runtime
    // whose peer_ask stays `pending` for human-in-the-loop inline reply testing.
    const offlinePat = await apiWrite<{ token: string }>(page, "POST", owner.id, "/api/tokens", {
      name: "offline-auditor-pat",
    });
    const offlineReg = await page.request.post("/api/daemon/register", {
      headers: { Authorization: `Bearer ${offlinePat.token}`, "X-Workspace-ID": owner.id },
      data: {
        machine_id: "offline-sec-enclave",
        machine_name: "Offline-Security-Enclave",
        boot_id: "22222222-2222-4222-8222-222222222222",
        daemon_secret: "offline-sec-secret-1234567890abcdef12",
        runtimes: [{ cli_kind: "claude", cli_version: "2.1.332", max_concurrency: 1 }],
      },
    });
    expect(offlineReg.ok(), await offlineReg.text()).toBe(true);
    const offlineRegBody = await offlineReg.json() as { runtimes: Array<{ id: string }> };

    const offlineAuditor = await apiWrite<{ id: string; name: string }>(page, "POST", owner.id, "/api/agents", {
      name: "Security Auditor",
      description: "Offline cryptography specialist answered by human",
      runtime_id: offlineRegBody.runtimes[0]!.id,
    });
    expect(offlineAuditor.id).toBeTruthy();

    // =========================================================================
    // 1. Multi-Agent Chat Switching & ProviderThread Session Delta Sync
    // =========================================================================
    const sidebar = page.getByRole("navigation", { name: t("workspaceNav"), exact: true });
    await sidebar.getByRole("link", { name: t("navChats"), exact: true }).click();

    const createdChat = await apiWrite<{ chat: { id: string } }>(page, "POST", owner.id, "/api/chats", {
      agent_id: codexAgent.id,
      title: "Cross-Harness Ledger Architecture",
    });
    await page.goto(`/${owner.slug}/chats/${createdChat.chat.id}`);

    const switcher = page.getByTestId("chat-agent-switcher");
    await expect(switcher).toBeVisible();
    await expect(switcher).toHaveValue(codexAgent.id);

    const composer = page.getByLabel(t("chatComposerLabel"));
    await composer.fill("Design the payment ledger schema");
    await composer.press("Meta+Enter");

    // Turn 1: Backend Codex cold-starts its native session.
    const turn1Text = page.getByText(/Codex chat reply \[session=codex-thread-[^\],]+, resumed=false, delta=false, full_history=false\]/u);
    await expect(turn1Text).toBeVisible({ timeout: 25_000 });
    const turn1Content = (await turn1Text.textContent()) ?? "";
    const firstCodexSession = /session=(codex-thread-[^\],]+)/u.exec(turn1Content)?.[1];
    expect(firstCodexSession).toBeTruthy();

    // Turn 2: User switches responder in ChatComposer toolbar to Architect Claude!
    await switcher.selectOption(claudeAgent.id);
    await expect(switcher).toHaveValue(claudeAgent.id);
    await composer.fill("Audit lock ordering and suggest partitioning");
    await composer.press("Meta+Enter");

    // Architect Claude sees full cold-start history from Turn 1, and UI renders handoff divider + Claude Code badge.
    await expect(
      page.getByText(/Claude Code chat reply \[session=claude-session-[^\],]+, resumed=false, delta=false, full_history=true\]/u),
    ).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId("chat-agent-handoff-divider").first()).toBeVisible();

    // Turn 3: User switches responder BACK to Backend Codex!
    // Backend Codex MUST resume its exact original `firstCodexSession` AND receive `delta=true, full_history=false`!
    await switcher.selectOption(codexAgent.id);
    await expect(switcher).toHaveValue(codexAgent.id);
    await composer.fill("Apply the partitioning recommendations");
    await composer.press("Meta+Enter");

    await expect(
      page.getByText(`Codex chat reply [session=${firstCodexSession}, resumed=true, delta=true, full_history=false]`),
    ).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId("chat-agent-handoff-divider")).toHaveCount(2);

    await shot(page, "01_v110_multi_agent_chat_delta_handoff.png");

    // =========================================================================
    // 2. Automated Agent-to-Agent Peer Ask / Reply Cooperative Suspend & Resume
    // =========================================================================
    const peerIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "Cross-Service Settlement Contract",
      description: "Implement settlement shard IDs [e2e:peer-ask:Architect Claude]",
      status_key: "in_progress",
      assignee: { type: "agent", id: codexAgent.id },
    });

    await page.goto(`/${owner.slug}/issues/${peerIssue.identifier}`);
    // Wait for full 3-leg P2P flow: Codex asks -> Claude replies -> WakePeerAskers resumes Codex (`resumed=true`)!
    await expect(
      page.getByText(/Codex completed delivery using peer reply \[resumed=true, session=codex-thread-/u),
    ).toBeVisible({ timeout: 35_000 });

    const peerSection = page.getByTestId("issue-peer-asks-section");
    await expect(peerSection).toBeVisible();
    await expect(peerSection.getByText("@Backend Codex → @Architect Claude")).toBeVisible();
    await expect(peerSection.getByText(t("peerAskStatusAnswered"))).toBeVisible();
    await expect(peerSection.getByText(t("peerAskResumeEnqueued"))).toBeVisible();
    await peerSection.scrollIntoViewIfNeeded();
    await shot(page, "02_v110_peer_ask_auto_resolved_and_resumed.png");

    // =========================================================================
    // 3. Human-in-the-Loop Peer Ask Reply UI (`代为回复` on Pending Peer Ask)
    // =========================================================================
    const humanPeerIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "KMS Envelope Nonce Policy",
      description: "Confirm nonce generation strategy [e2e:peer-ask:Security Auditor]",
      status_key: "in_progress",
      assignee: { type: "agent", id: codexAgent.id },
    });

    await page.goto(`/${owner.slug}/issues/${humanPeerIssue.identifier}`);
    const humanPeerSection = page.getByTestId("issue-peer-asks-section");
    await expect(humanPeerSection.getByText("@Backend Codex → @Security Auditor")).toBeVisible({ timeout: 25_000 });
    await expect(humanPeerSection.getByText(t("peerAskStatusPending"))).toBeVisible();

    // Open inline human reply form in the sidebar and capture screenshot before submitting!
    await humanPeerSection.getByRole("button", { name: t("peerAskReplyButton"), exact: true }).click();
    const replyBox = humanPeerSection.getByLabel(t("peerAskReplyInputLabel"));
    await expect(replyBox).toBeVisible();
    await replyBox.fill("Use 96-bit CSPRNG random nonces rotated per DEK version.");
    await humanPeerSection.scrollIntoViewIfNeeded();
    await shot(page, "03_v110_peer_ask_pending_human_reply_form.png");

    await humanPeerSection.getByRole("button", { name: t("peerAskReplySubmit"), exact: true }).click();
    await expect(humanPeerSection.getByText(t("peerAskStatusAnswered"))).toBeVisible({ timeout: 15_000 });
    await expect(
      page.getByText(/Codex completed delivery using peer reply \[resumed=true, session=codex-thread-/u),
    ).toBeVisible({ timeout: 25_000 });

    // =========================================================================
    // 4. Long-Running Task Milestone Checkpoint (`checkpoint --continue --fresh-session`)
    // =========================================================================
    const checkpointIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "Multi-Stage Overnight Ledger Backfill",
      description: "Execute multi-stage migration with clean context handoff [e2e:checkpoint-continue]",
      status_key: "in_progress",
      assignee: { type: "agent", id: codexAgent.id },
    });

    await page.goto(`/${owner.slug}/issues/${checkpointIssue.identifier}`);
    await expect(
      page.getByText("[Checkpoint] Completed Stage 1 schema migration; next leg: Stage 2 backfill"),
    ).toBeVisible({ timeout: 25_000 });
    // Leg 2 MUST run with `resumed=false` because `--fresh-session=true` wiped the bloated session!
    await expect(
      page.getByText(/Codex completed Stage 2 after checkpoint handoff \[resumed=false, session=codex-thread-/u),
    ).toBeVisible({ timeout: 25_000 });

    // Verify the `checkpoint_continue` (`阶段存盘续跑`) trigger label is visible in the issue runs section!
    const checkpointBadge = page.getByText(t("runTriggerCheckpointContinue")).first();
    await expect(checkpointBadge).toBeVisible();
    await checkpointBadge.scrollIntoViewIfNeeded();
    await shot(page, "04_v110_long_task_checkpoint_continuation.png");
  });
});
