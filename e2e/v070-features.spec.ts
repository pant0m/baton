import crypto from "node:crypto";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { account, verifyEmail } from "./support/browser";
import { workspace, write } from "./support/work";

async function apiPost<T>(page: Page, wsId: string, endpoint: string, data?: object): Promise<T> {
  const res = await write(page, "POST", endpoint, wsId, data);
  if (!res.ok()) {
    throw new Error(`POST ${endpoint} -> ${res.status()} ${await res.text()}`);
  }
  return await res.json() as T;
}

test("v0.7.0 end-to-end: plugins, autopilots, quick actions, VCS PR webhooks, inbox snooze & member RBAC", async ({ page, browser, baseURL }) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);

  const tokenRes = await apiPost<{ token: string }>(page, owner.id, "/api/tokens", { name: "v070-e2e-daemon" });
  const rtRes = await page.request.post("/api/daemon/register", {
    headers: { Authorization: `Bearer ${tokenRes.token}`, "X-Workspace-ID": owner.id },
    data: {
      machine_id: "e2e-v070-host",
      machine_name: "e2e-host",
      boot_id: "33333333-3333-4333-8333-333333333333",
      daemon_secret: "e2e-v070-secret-1234567890abcdef1234",
      runtimes: [{ cli_kind: "claude", cli_version: "1.0.55", max_concurrency: 2 }],
    },
  });
  expect(rtRes.ok(), await rtRes.text()).toBe(true);
  const rtId = ((await rtRes.json()) as { runtimes: { id: string }[] }).runtimes[0]!.id;

  const agentRes = await apiPost<{ id?: string; agent?: { id: string } }>(page, owner.id, "/api/agents", {
    name: "E2E Reviewer",
    runtime_id: rtId,
    description: "Automated code reviewer",
  });
  const agentId = agentRes.agent?.id ?? agentRes.id!;

  // Capture standard default workflow before creating a review-gated default workflow
  const initialWfs = await (await page.request.get("/api/workflows", {
    headers: { "X-Workspace-ID": owner.id },
  })).json() as { workflows: { id: string; is_default: boolean }[] };
  const standardWfId = initialWfs.workflows.find((w) => w.is_default)?.id;

  const meOwner = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };
  const customWf = await apiPost<{ id?: string; workflow?: { id: string } }>(page, owner.id, "/api/workflows", {
    name: "E2E Review Gate Flow",
    steps: [
      { status_key: "backlog" },
      { status_key: "todo" },
      { status_key: "in_progress" },
      {
        status_key: "in_review",
        requires_review: true,
        handler: { type: "member", id: meOwner.user.id },
        instructions: "Verify unit tests and security boundaries.",
        next_status_key: "done",
        back_status_key: "in_progress",
      },
      { status_key: "done" },
      { status_key: "cancelled" },
    ],
  });
  const customWfId = customWf.workflow?.id ?? customWf.id!;
  await apiPost(page, owner.id, `/api/workflows/${customWfId}/default`, {});

  const projRes = await apiPost<{ id?: string; project?: { id: string } }>(page, owner.id, "/api/projects", {
    name: "V070 Core",
  });
  const projId = projRes.project?.id ?? projRes.id!;
  const fastProjRes = await apiPost<{ id?: string; project?: { id: string } }>(page, owner.id, "/api/projects", {
    name: "V070 Fast",
    workflow_id: standardWfId,
  });
  const fastProjId = fastProjRes.project?.id ?? fastProjRes.id!;

  await apiPost(page, owner.id, `/api/projects/${projId}/resources`, {
    kind: "repository",
    label: "org/repo",
    ref: { url: "https://github.com/org/repo" },
  });

  // 1. Install official Harness plugin template & bind to agent
  await page.goto(`/${owner.slug}/settings/plugins`);
  await expect(page.getByRole("heading", { name: t("settingsPlugins"), exact: true })).toBeVisible();
  const catalogList = page.getByRole("list", { name: t("pluginsCatalogTitle") });
  await catalogList.getByRole("listitem").filter({ hasText: "代码审查 Harness" }).getByRole("button", { name: t("pluginInstallOneClick") }).click();
  await expect(page.getByRole("list", { name: t("pluginsInstalledTitle") }).getByText("代码审查 Harness", { exact: true })).toBeVisible();

  // 2. Create & manually trigger an Autopilot
  await page.goto(`/${owner.slug}/settings/autopilots`);
  await page.getByRole("button", { name: t("autopilotCreateButton") }).first().click();
  const apDialog = page.getByRole("dialog", { name: t("autopilotDialogTitle") });
  await apDialog.getByLabel(t("autopilotNameLabel")).fill("Nightly Audit");
  await apDialog.getByLabel(t("autopilotCronLabel")).fill("0 9 * * *");
  await apDialog.getByLabel(t("autopilotTitleTemplateLabel")).fill("Audit {{date}}");
  await apDialog.getByRole("button", { name: t("autopilotCreateSubmit") }).click();
  await expect(apDialog).toBeHidden({ timeout: 10_000 });
  await page.getByRole("button", { name: t("autopilotRunNowNamed", { name: "Nightly Audit" }) }).click();
  await expect(page.getByText(/已触发运行/u)).toBeVisible({ timeout: 10_000 });

  // 3. Create Quick Action targeting in_review
  await page.goto(`/${owner.slug}/settings/quick-actions`);
  await page.getByRole("button", { name: t("quickActionCreateButton") }).first().click();
  const qaDialog = page.getByRole("dialog", { name: t("quickActionDialogCreateTitle") });
  await qaDialog.getByLabel(t("quickActionNameLabel")).fill("Security Check");
  await qaDialog.getByLabel(t("quickActionPromptLabel")).fill("Check auth boundaries and validation.");
  await qaDialog.getByLabel(t("quickActionTargetActorLabel")).selectOption(`agent:${agentId}`);
  await qaDialog.getByLabel(t("quickActionTargetStatusLabel")).selectOption("in_review");
  await qaDialog.getByRole("button", { name: t("save") }).click();
  await expect(qaDialog).toBeHidden({ timeout: 10_000 });

  // 4. Configure VCS webhook secret
  const vcsSecret = "e2e-v070-vcs-secret-key";
  await page.goto(`/${owner.slug}/settings/code`);
  await page.getByLabel(t("codeVcsWebhookSecretLabel")).fill(vcsSecret);
  await page.getByRole("button", { name: t("codeVcsWebhookSecretSave") }).click();
  await expect(page.getByText(t("codeVcsWebhookSecretActive"))).toBeVisible();

  // 5. Configure PreComplete Verification Policy on project repository
  await page.goto(`/${owner.slug}/projects/${projId}`);
  await page.getByRole("button", { name: t("projectEditResource", { name: "org/repo" }) }).click();
  const repoDlg = page.getByRole("dialog");
  await repoDlg.getByText(t("projectVerificationHeading")).click();
  await repoDlg.getByRole("button", { name: t("projectVerificationAddCheck") }).click();
  await repoDlg.getByLabel(t("projectVerificationCheckName")).fill("unit-tests");
  await repoDlg.getByLabel(t("projectVerificationCheckCommand")).fill("go test ./...");
  await repoDlg.getByRole("button", { name: t("save") }).click();
  await expect(repoDlg).toBeHidden({ timeout: 10_000 });
  await expect(page.getByText(t("projectVerificationChecksBadge", { count: 1 }))).toBeVisible();

  // 6. Invite a regular member and verify non-admin RBAC + shared flows
  await page.goto(`/${owner.slug}/settings/members`);
  await page.getByRole("button", { name: t("membersInviteAction"), exact: true }).click();
  const invDialog = page.getByRole("dialog", { name: t("inviteDialogTitle"), exact: true });
  const memberUser = account();
  await invDialog.getByLabel(t("inviteEmailLabel"), { exact: true }).fill(memberUser.email);
  await invDialog.getByRole("button", { name: t("inviteCreateSubmit"), exact: true }).click();
  const invCreated = page.getByRole("dialog", { name: t("inviteDialogCreatedTitle"), exact: true });
  const inviteUrl = (await invCreated.locator("code").innerText()).trim();
  await invCreated.getByRole("button", { name: t("close"), exact: true }).click();

  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    await memberPage.goto(new URL(inviteUrl).pathname);
    await memberPage.getByRole("button", { name: t("inviteLoginToJoin"), exact: true }).click();
    await verifyEmail(memberPage, memberUser.email);
    await memberPage.getByRole("button", { name: t("inviteJoinWorkspace"), exact: true }).click();
    await memberPage.waitForURL(new RegExp(`/${owner.slug}/`), { timeout: 15_000 });

    await memberPage.goto(`/${owner.slug}/agents/${agentId}`);
    await expect(memberPage.getByRole("button", { name: t("agentStartChat") })).toBeVisible();
    await expect(memberPage.getByRole("button", { name: t("agentAssignIssue") })).toBeVisible();

    await memberPage.goto(`/${owner.slug}/settings/members`);
    await expect(memberPage.getByRole("button", { name: t("memberLeaveWorkspace") })).toBeVisible();

    const issue = await apiPost<{ id: string; identifier: string }>(memberPage, owner.id, "/api/issues", {
      title: "Verify PR Sidebar & Quick Actions",
      project_id: projId,
      status_key: "in_progress",
      assignee_type: "member",
      assignee_id: meOwner.user.id,
    });
    await apiPost(memberPage, owner.id, `/api/issues/${issue.id}/comments`, {
      body: `[@${meOwner.user.name}](mention://member/${meOwner.user.id}) Please verify.`,
    });

    // Signed GitHub PR opened webhook
    const prPayload = JSON.stringify({
      action: "opened",
      number: 77,
      repository: { full_name: "org/repo" },
      pull_request: {
        number: 77,
        title: `feat: sync (${issue.identifier})`,
        body: `Closes ${issue.identifier}`,
        html_url: "https://github.com/org/repo/pull/77",
        state: "open",
        draft: false,
        merged: false,
        additions: 120,
        deletions: 14,
        changed_files: 4,
        head: { ref: "feat/sync" },
      },
    });
    const prSig = "sha256=" + crypto.createHmac("sha256", vcsSecret).update(prPayload).digest("hex");
    const whRes = await page.request.post(`/api/vcs/webhooks/${owner.slug}`, {
      headers: { "Content-Type": "application/json", "X-GitHub-Event": "pull_request", "X-Hub-Signature-256": prSig },
      data: prPayload,
    });
    expect(whRes.ok(), await whRes.text()).toBe(true);

    // Starting an agent would archive the owner's own notifications on the issue; keep them for the inbox checks below.
    const keepOnTrigger = await write(page, "PATCH", "/api/me/notification-preferences", owner.id, { auto_archive: "done" });
    expect(keepOnTrigger.ok(), await keepOnTrigger.text()).toBe(true);

    // Owner sees PR #77 & Quick Action immediately on Issue page and executes Quick Action into review gate
    await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
    await expect(page.getByText("#77")).toBeVisible({ timeout: 10_000 });
    await expect(page.getByText("+120")).toBeVisible();
    await page.getByRole("button", { name: "Security Check" }).click();
    await expect(page.getByRole("status").filter({ hasText: "Security Check" })).toBeVisible({ timeout: 10_000 });

    // Owner Inbox shows mention cleanly stripped of mention:// URI and supports snooze
    await page.goto(`/${owner.slug}/inbox`);
    await expect(page.getByText(issue.identifier).first()).toBeVisible({ timeout: 10_000 });
    await expect(page.getByText(/mention:\/\//u)).toHaveCount(0);
    const inboxList = page.getByRole("list", { name: t("inboxTabInbox") });
    const firstInboxRow = inboxList.getByRole("listitem").first();
    await firstInboxRow.hover();
    await firstInboxRow.getByRole("button", { name: t("inboxSnooze") }).click();
    await page.getByRole("menuitem", { name: t("inboxSnooze1h") }).click();
    await page.getByRole("button", { name: t("inboxTabSnoozed"), exact: true }).first().click();
    const firstSnoozedRow = page.getByRole("list", { name: t("inboxTabSnoozed") }).getByRole("listitem").first();
    await firstSnoozedRow.hover();
    await expect(firstSnoozedRow.getByRole("button", { name: t("inboxUnsnooze") })).toBeVisible({ timeout: 10_000 });
    await firstSnoozedRow.click({ button: "right" });
    await expect(page.getByRole("menu", { name: t("inboxContextMenu") }).getByRole("menuitem", { name: t("inboxUnsnooze"), exact: true })).toBeVisible();
    await page.keyboard.press("Escape");

    // PR merged webhook respects review gate on gated workflow, auto-transitions on standard workflow
    const gatedIssue = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
      title: "Gated PR merge",
      project_id: projId,
      status_key: "in_progress",
    });
    const gatedPayload = JSON.stringify({
      action: "closed",
      number: 78,
      repository: { full_name: "org/repo" },
      pull_request: {
        number: 78,
        title: `fix: gated (${gatedIssue.identifier})`,
        body: `Fixes ${gatedIssue.identifier}`,
        html_url: "https://github.com/org/repo/pull/78",
        state: "closed",
        merged: true,
        merged_at: new Date().toISOString(),
        head: { ref: "fix/gated" },
      },
    });
    const gatedRes = await page.request.post(`/api/vcs/webhooks/${owner.slug}`, {
      headers: {
        "Content-Type": "application/json",
        "X-GitHub-Event": "pull_request",
        "X-Hub-Signature-256": "sha256=" + crypto.createHmac("sha256", vcsSecret).update(gatedPayload).digest("hex"),
      },
      data: gatedPayload,
    });
    expect(gatedRes.ok()).toBe(true);
    expect(((await gatedRes.json()) as { transitioned?: string[] }).transitioned ?? []).not.toContain(gatedIssue.identifier);

    const fastIssue = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
      title: "Standard PR merge",
      project_id: fastProjId,
      status_key: "in_progress",
    });
    const fastPayload = JSON.stringify({
      action: "closed",
      number: 79,
      repository: { full_name: "org/repo" },
      pull_request: {
        number: 79,
        title: `fix: fast (${fastIssue.identifier})`,
        body: `Fixes ${fastIssue.identifier}`,
        html_url: "https://github.com/org/repo/pull/79",
        state: "closed",
        merged: true,
        merged_at: new Date().toISOString(),
        head: { ref: "fix/fast" },
      },
    });
    const fastRes = await page.request.post(`/api/vcs/webhooks/${owner.slug}`, {
      headers: {
        "Content-Type": "application/json",
        "X-GitHub-Event": "pull_request",
        "X-Hub-Signature-256": "sha256=" + crypto.createHmac("sha256", vcsSecret).update(fastPayload).digest("hex"),
      },
      data: fastPayload,
    });
    expect(fastRes.ok()).toBe(true);
    expect(((await fastRes.json()) as { transitioned?: string[] }).transitioned ?? []).toContain(fastIssue.identifier);
  } finally {
    await memberContext.close();
  }
});
