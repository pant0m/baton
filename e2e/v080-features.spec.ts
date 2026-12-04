import fs from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

async function apiPost<T>(page: Page, wsId: string, endpoint: string, data?: object): Promise<T> {
  const res = await write(page, "POST", endpoint, wsId, data);
  if (!res.ok()) {
    throw new Error(`POST ${endpoint} -> ${res.status()} ${await res.text()}`);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

async function maybeShot(page: Page, name: string) {
  const dir = process.env.BATON_V080_SHOT_DIR;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(dir, name) });
}

test.use({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });

test("v0.8.0 end-to-end: failover routing, run compare, inline review diff & line comments, squad DAG swimlane, git plugin UI & multi-turn chat synthesis", async ({ page }) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);
  const meOwner = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };

  // Register 2 online runtimes (claude + codex) via daemon register
  const tokenRes = await apiPost<{ token: string }>(page, owner.id, "/api/tokens", { name: "v080-e2e-daemon" });
  const daemonHeaders = { Authorization: `Bearer ${tokenRes.token}`, "X-Workspace-ID": owner.id };
  const regRes = await page.request.post("/api/daemon/register", {
    headers: daemonHeaders,
    data: {
      machine_id: "e2e-v080-host",
      machine_name: "MacBook-Pro-v080",
      boot_id: "44444444-4444-4444-8444-444444444444",
      daemon_secret: "e2e-v080-secret-1234567890abcdef1234",
      runtimes: [
        { cli_kind: "claude", cli_version: "2.1.12", max_concurrency: 2 },
        { cli_kind: "codex", cli_version: "0.114.0", max_concurrency: 2 },
      ],
    },
  });
  expect(regRes.ok(), await regRes.text()).toBe(true);
  const regBody = await regRes.json() as { runtimes: Array<{ id: string; cli_kind: string; generation: number }> };
  const claudeRt = regBody.runtimes.find(r => r.cli_kind === "claude")!;
  const codexRt = regBody.runtimes.find(r => r.cli_kind === "codex")!;

  const agentRes = await apiPost<{ id?: string; agent?: { id: string } }>(page, owner.id, "/api/agents", {
    name: "Baton 核心工程师",
    runtime_id: claudeRt.id,
    model: "claude-sonnet-4-6",
    description: "主引擎 Claude + 备选引擎 Codex",
  });
  const agentId = agentRes.agent?.id ?? agentRes.id!;

  // 1. Configure Failover Route via Agent Settings -> 降级路由 tab
  await page.goto(`/${owner.slug}/agents/${agentId}`);
  await page.getByRole("button", { name: t("agentMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("agentRuntimeSettings"), exact: true }).click();
  const dlg = page.getByRole("dialog", { name: t("agentSettingsDialogLabel") });
  await dlg.getByRole("button", { name: t("agentSettingsTabFailover") }).first().click();
  await dlg.getByRole("button", { name: t("agentFailoverAddHop") }).click();
  await dlg.getByLabel(t("agentFailoverRuntime")).selectOption(codexRt.id);
  await dlg.getByLabel(t("agentFailoverModel")).fill("gpt-5.4");
  const quotaCheckbox = dlg.getByRole("checkbox", { name: t("agentFailoverErrorQuotaExceeded") });
  if (!(await quotaCheckbox.isChecked())) {
    await quotaCheckbox.check();
  }
  await maybeShot(page, "01_v080_agent_failover_routing.png");
  await dlg.getByRole("button", { name: t("save") }).click();
  await expect(dlg.getByText(t("agentSettingsUnsavedBadge"))).toBeHidden({ timeout: 10_000 });
  await dlg.getByRole("button", { name: t("close") }).click();
  await expect(dlg).toBeHidden({ timeout: 5_000 });

  // Create review-gated workflow + project
  const reviewWf = await apiPost<{ id?: string; workflow?: { id: string } }>(page, owner.id, "/api/workflows", {
    name: "v0.8 验收标准流",
    steps: [
      { status_key: "backlog" },
      { status_key: "todo" },
      { status_key: "in_progress" },
      {
        status_key: "in_review",
        requires_review: true,
        handler: { type: "member", id: meOwner.user.id },
        instructions: "核对代码 Diff 并确认行级批注清零。",
        next_status_key: "done",
        back_status_key: "in_progress",
      },
      { status_key: "done" },
      { status_key: "cancelled" },
    ],
  });
  const reviewWfId = reviewWf.workflow?.id ?? reviewWf.id!;
  const projRes = await apiPost<{ id?: string; project?: { id: string } }>(page, owner.id, "/api/projects", {
    name: "Baton v0.8 Core",
    workflow_id: reviewWfId,
  });
  const projId = projRes.project?.id ?? projRes.id!;

  // Create issue assigned to agent -> triggers Run #1 on Claude runtime
  const issue = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
    title: "实现自动降级接力与内联 Diff 审核",
    description: "验证配额耗尽自动切换 Codex 并在验收门禁审查代码 Diff。",
    project_id: projId,
    status_key: "in_progress",
    assignee: { type: "agent", id: agentId },
  });

  // Claim Run #1 on Claude -> Start -> Append 1 tool event -> Fail with quota_exceeded!
  const claim1Res = await page.request.post("/api/daemon/runs/claim", {
    headers: daemonHeaders,
    data: { runtime_id: claudeRt.id, generation: claudeRt.generation },
  });
  expect(claim1Res.status(), await claim1Res.text()).toBe(200);
  const bundle1 = await claim1Res.json() as { run: { id: string } };
  const run1Id = bundle1.run.id;

  const start1Res = await page.request.post(`/api/daemon/runs/${run1Id}/start`, {
    headers: daemonHeaders,
    data: { runtime_id: claudeRt.id, generation: claudeRt.generation },
  });
  expect(start1Res.ok(), await start1Res.text()).toBe(true);

  const ev1Res = await page.request.post(`/api/daemon/runs/${run1Id}/events`, {
    headers: daemonHeaders,
    data: {
      runtime_id: claudeRt.id,
      generation: claudeRt.generation,
      events: [
        { seq: 1, kind: "tool_start", payload: { callId: "c1", name: "read_file" }, created_at: new Date().toISOString() },
        { seq: 2, kind: "tool_end", payload: { callId: "c1", name: "read_file", isError: false }, created_at: new Date().toISOString() },
      ],
    },
  });
  expect(ev1Res.ok(), await ev1Res.text()).toBe(true);

  const finish1Res = await page.request.post(`/api/daemon/runs/${run1Id}/finish`, {
    headers: daemonHeaders,
    data: {
      runtime_id: claudeRt.id,
      generation: claudeRt.generation,
      outcome: "failed",
      failure_kind: "permanent",
      failure_code: "quota_exceeded",
      failure_message: "upstream quota reached",
    },
  });
  expect(finish1Res.ok(), await finish1Res.text()).toBe(true);
  const finish1 = await finish1Res.json() as { retry_run_id: string | null };
  expect(finish1.retry_run_id).toBeTruthy();

  // Claim automatic Hop 1 failover Run #2 on Codex runtime!
  const claim2Res = await page.request.post("/api/daemon/runs/claim", {
    headers: daemonHeaders,
    data: { runtime_id: codexRt.id, generation: codexRt.generation },
  });
  expect(claim2Res.status(), await claim2Res.text()).toBe(200);
  const bundle2 = await claim2Res.json() as {
    run: { id: string; route_index: number; routed_from_run_id: string; route_reason: string; effective_model: string };
    agent: { model: string };
  };
  const run2Id = bundle2.run.id;
  expect(run2Id).toBe(finish1.retry_run_id);
  expect(bundle2.run.route_index).toBe(1);
  expect(bundle2.run.routed_from_run_id).toBe(run1Id);
  expect(bundle2.agent.model).toBe("gpt-5.4");

  const start2Res = await page.request.post(`/api/daemon/runs/${run2Id}/start`, {
    headers: daemonHeaders,
    data: { runtime_id: codexRt.id, generation: codexRt.generation },
  });
  expect(start2Res.ok(), await start2Res.text()).toBe(true);

  const ev2Res = await page.request.post(`/api/daemon/runs/${run2Id}/events`, {
    headers: daemonHeaders,
    data: {
      runtime_id: codexRt.id,
      generation: codexRt.generation,
      events: [
        { seq: 1, kind: "tool_start", payload: { callId: "c1", name: "read_file" }, created_at: new Date().toISOString() },
        { seq: 2, kind: "tool_end", payload: { callId: "c1", name: "read_file", isError: false }, created_at: new Date().toISOString() },
        { seq: 3, kind: "tool_start", payload: { callId: "c2", name: "apply_patch" }, created_at: new Date().toISOString() },
        { seq: 4, kind: "tool_end", payload: { callId: "c2", name: "apply_patch", isError: false }, created_at: new Date().toISOString() },
        { seq: 5, kind: "message", payload: { role: "assistant", phase: "final", text: "Codex gpt-5.4 接力完成实现并通过全部验证检查。" }, created_at: new Date().toISOString() },
      ],
    },
  });
  expect(ev2Res.ok(), await ev2Res.text()).toBe(true);

  // Upload real unified Git Diff to Run #2!
  const samplePatch = [
    "diff --git a/server/internal/daemon/harness.go b/server/internal/daemon/harness.go",
    "--- a/server/internal/daemon/harness.go",
    "+++ b/server/internal/daemon/harness.go",
    "@@ -40,4 +40,6 @@ func runPreCompleteChecks() {",
    "   env := stripBatonEnv(os.Environ())",
    "-  return runLegacy(env)",
    "+  res := runIsolatedVerification(ctx, workDir, env)",
    "+  if !res.Passed { return ErrVerificationFailed }",
    "+  return nil",
    " }",
  ].join("\n");
  const diffRes = await page.request.put(`/api/daemon/runs/${run2Id}/diff`, {
    headers: daemonHeaders,
    data: {
      runtime_id: codexRt.id,
      generation: codexRt.generation,
      base_sha: "1111111111111111111111111111111111111111",
      head_sha: "2222222222222222222222222222222222222222",
      branch_name: "baton/failover-diff",
      files: [{ path: "server/internal/daemon/harness.go", status: "M", additions: 3, deletions: 1 }],
      patch_text: samplePatch,
      total_additions: 3,
      total_deletions: 1,
    },
  });
  expect(diffRes.ok(), await diffRes.text()).toBe(true);

  const finish2Res = await page.request.post(`/api/daemon/runs/${run2Id}/finish`, {
    headers: daemonHeaders,
    data: {
      runtime_id: codexRt.id,
      generation: codexRt.generation,
      outcome: "completed",
      final_text: "Codex gpt-5.4 接力完成实现并通过全部验证检查。",
    },
  });
  expect(finish2Res.ok(), await finish2Res.text()).toBe(true);

  // 2. Verify Run Detail failover banner + navigate straight to Run Replay Compare!
  await page.goto(`/${owner.slug}/runs/${run2Id}`);
  await expect(page.getByText(t("runFailoverEffectiveModel", { model: "gpt-5.4" }))).toBeVisible({ timeout: 10_000 });
  await page.getByRole("link", { name: t("runCompareFailoverSource") }).click();
  await expect(page.getByRole("heading", { name: t("runCompareTitle") })).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText("gpt-5.4").first()).toBeVisible();
  await maybeShot(page, "02_v080_run_compare.png");
  await page.getByRole("button", { name: t("runCompareTabTools") }).click();
  await expect(page.getByText("apply_patch")).toBeVisible();

  // 3. Submit review round -> Inspect Inline Git Diff -> Add Line Comment -> Return with Line Comments!
  await apiPost(page, owner.id, `/api/issues/${issue.id}/move`, {
    status_key: "in_review",
    review_summary: "已完成核心改动并上传 Diff，请审核。",
  });
  await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
  await page.getByRole("button", { name: t("reviewTitle"), exact: true }).click();
  await expect(page.getByText(t("reviewDiffTitle"))).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText("runIsolatedVerification")).toBeVisible();
  await page.getByRole("button", { name: t("reviewDiffAddCommentOnLine", { line: 42 }) }).click();
  await page.getByLabel(t("reviewDiffCommentLabel")).fill("请补充 docker_worktree 容器剥离 BATON_RUN_TOKEN 的单测断言。");
  await page.getByRole("button", { name: t("reviewDiffCommentSubmit") }).click();
  await expect(page.getByText("请补充 docker_worktree 容器剥离 BATON_RUN_TOKEN 的单测断言。")).toBeVisible({ timeout: 10_000 });
  await expect(page.getByRole("button", { name: t("reviewReturnWithComments", { count: 1 }) })).toBeVisible();
  await maybeShot(page, "03_v080_review_inline_diff_comments.png");

  // 4. Squad Sub-Issue Realtime DAG Swimlane (Issue Detail toggle + Squad Detail active graph)
  const squadRes = await apiPost<{ id?: string; squad?: { id: string } }>(page, owner.id, "/api/squads", {
    name: "Baton v0.8 攻坚小队",
    mode: "leader_dispatch",
    leader_agent_id: agentId,
    members: [{ member_type: "agent", member_id: agentId, role: "队长" }],
  });
  const squadId = squadRes.squad?.id ?? squadRes.id!;

  const epic = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
    title: "v0.8 全栈编排总任务",
    assignee: { type: "squad", id: squadId },
    status_key: "in_progress",
  });
  const sub1 = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
    title: "定义 Migration 046 契约",
    parent_id: epic.id,
    status_key: "done",
  });
  const sub2 = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
    title: "实现后端降级状态机",
    parent_id: epic.id,
    status_key: "in_progress",
  });
  const sub3 = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
    title: "执行端到端 E2E 回归",
    parent_id: epic.id,
    status_key: "todo",
  });
  await apiPost(page, owner.id, `/api/issues/${sub2.id}/dependencies`, { blocker: sub1.id });
  await apiPost(page, owner.id, `/api/issues/${sub3.id}/dependencies`, { blocker: sub2.id });

  await page.goto(`/${owner.slug}/issues/${epic.identifier}`);
  await page.getByRole("button", { name: t("subIssueViewDag") }).click();
  await expect(page.getByText(t("dagStageLabel", { stage: 1 }))).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText(t("dagStageLabel", { stage: 2 }))).toBeVisible();
  await expect(page.getByText(t("dagStageLabel", { stage: 3 }))).toBeVisible();
  await maybeShot(page, "04_v080_subtask_dag_swimlane.png");

  await page.goto(`/${owner.slug}/squads/${squadId}`);
  await expect(page.getByText(t("squadActiveDagTitle"))).toBeVisible({ timeout: 10_000 });

  // 5. Multi-Turn Chat Synthesis & Atomic Issue Bundle
  const chatRes = await apiPost<{ id?: string; chat?: { id: string } }>(page, owner.id, "/api/chats", {
    agent_id: agentId,
    title: "v0.8 架构讨论",
    visibility: "workspace",
  });
  const chatId = chatRes.chat?.id ?? chatRes.id!;
  await apiPost(page, owner.id, `/api/chats/${chatId}/messages`, {
    body: "我们需要把 Git 插件导入和运行轨迹对比一起做成零外键方案。\n\n验收标准：\n- [ ] 必须通过 lockorder 与 archtest\n- [ ] 包含 .mcp.json 显式信任确认\n\n步骤：\n1. 实现服务端 Git API 预检接口\n2. 实现前端两步安装弹窗",
  });

  await page.goto(`/${owner.slug}/chats/${chatId}`);
  await page.getByRole("button", { name: t("chatMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("chatSynthesisOpen"), exact: true }).click();
  const synDlg = page.getByRole("dialog", { name: t("chatSynthesisDialogTitle") });
  await expect(synDlg).toBeVisible({ timeout: 10_000 });
  await expect(synDlg.getByText("实现服务端 Git API 预检接口")).toBeVisible({ timeout: 10_000 });
  await maybeShot(page, "05_v080_chat_synthesis_bundle.png");
  await synDlg.getByRole("button", { name: t("chatSynthesisPublishSubmit") }).click();
  await expect(synDlg.getByText(t("chatSynthesisReceiptTitle"))).toBeVisible({ timeout: 10_000 });
  await synDlg.getByRole("button", { name: t("chatSynthesisReceiptDone") }).click();

  // 6. Git Plugin Import Dialog smoke check
  await page.goto(`/${owner.slug}/settings/plugins`);
  await page.getByRole("button", { name: t("pluginsGitInstallButton") }).click();
  const gitDlg = page.getByRole("dialog", { name: t("pluginsGitDialogTitle") });
  await expect(gitDlg).toBeVisible();
  await gitDlg.getByLabel(t("pluginsGitUrlLabel")).fill("https://github.com/pant0m/baton-security-kit/tree/main");
  await maybeShot(page, "06_v080_git_plugin_import.png");
  await page.keyboard.press("Escape");
});
