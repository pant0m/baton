import fs from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { chooseIssueProperty, pickComposerChipById, workspace, write } from "./support/work";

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

async function maybeShot(page: Page, name: string) {
  const dir = process.env.BATON_V090_SHOT_DIR;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(dir, name) });
}

test.use({ viewport: { width: 1440, height: 920 }, deviceScaleFactor: 2 });

test("v0.9.0 E2E: workspace issue types & dynamic fields, owner vs assignee + independent summon chats + @mention receipts, and agent dispatch health & smoke check", async ({
  page,
  browser,
  baseURL,
}) => {
  test.setTimeout(60_000);
  const owner = await workspace(page);
  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    const bob = await joinAsMember(memberPage, owner);

    // Register 2 online runtimes (`codex` + `claude`) via real daemon HTTP protocol.
    const tokenRes = await apiWrite<{ token: string }>(page, "POST", owner.id, "/api/tokens", { name: "v090-e2e-daemon" });
    const daemonHeaders = { Authorization: `Bearer ${tokenRes.token}`, "X-Workspace-ID": owner.id };
    const regRes = await page.request.post("/api/daemon/register", {
      headers: daemonHeaders,
      data: {
        machine_id: "e2e-v090-mac",
        machine_name: "Mac-Studio-Prod",
        boot_id: "66666666-6666-4666-8666-666666666666",
        daemon_secret: "e2e-v090-secret-1234567890abcdef1234",
        runtimes: [
          { cli_kind: "codex", cli_version: "0.114.0", max_concurrency: 2 },
          { cli_kind: "claude", cli_version: "2.1.12", max_concurrency: 2 },
        ],
      },
    });
    expect(regRes.ok(), await regRes.text()).toBe(true);
    const regBody = await regRes.json() as { runtimes: Array<{ id: string; cli_kind: string; generation: number }> };
    const codexRt = regBody.runtimes.find(r => r.cli_kind === "codex")!;
    const claudeRt = regBody.runtimes.find(r => r.cli_kind === "claude")!;

    const devAgentRes = await apiWrite<{ id?: string; agent?: { id: string } }>(page, "POST", owner.id, "/api/agents", {
      name: "订单研发智能体",
      runtime_id: codexRt.id,
      model: "gpt-5.4",
      description: "负责核心结算与止损修复",
    });
    const devAgentId = devAgentRes.agent?.id ?? devAgentRes.id!;

    const auditAgentRes = await apiWrite<{ id?: string; agent?: { id: string } }>(page, "POST", owner.id, "/api/agents", {
      name: "安全审计智能体",
      runtime_id: claudeRt.id,
      model: "claude-sonnet-4-6",
      description: "负责权限与风控协助审查",
    });
    const auditAgentId = auditAgentRes.agent?.id ?? auditAgentRes.id!;

    // Seed a real failed run on `auditAgent` via daemon claim -> start -> finish(failed) so Agent Readiness warnings render!
    const seedFailIssue = await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/issues", {
      title: "历史安全基线巡检",
      status_key: "in_progress",
      assignee: { type: "agent", id: auditAgentId },
    });
    const claimAudit = await page.request.post("/api/daemon/runs/claim", {
      headers: daemonHeaders,
      data: { runtime_id: claudeRt.id, generation: claudeRt.generation },
    });
    expect(claimAudit.status(), await claimAudit.text()).toBe(200);
    const claimedAuditRun = (await claimAudit.json() as { run: { id: string } }).run.id;
    await page.request.post(`/api/daemon/runs/${claimedAuditRun}/start`, {
      headers: daemonHeaders,
      data: { runtime_id: claudeRt.id, generation: claudeRt.generation },
    });
    const failAudit = await page.request.post(`/api/daemon/runs/${claimedAuditRun}/finish`, {
      headers: daemonHeaders,
      data: {
        runtime_id: claudeRt.id,
        generation: claudeRt.generation,
        outcome: "failed",
        failure_kind: "permanent",
        failure_code: "quota_exceeded",
        failure_message: "上游模型配额耗尽 (429)",
      },
    });
    expect(failAudit.ok(), await failAudit.text()).toBe(true);
    // Clean up the temporary seed issue from the board while preserving the workspace-visible failed run history?
    // Keep it in `done` or another project? Actually moving `seedFailIssue` to `done` keeps `runs.issue_id` visible in `GetLatestVisibleWorkspaceRunsByAgents`!
    await apiWrite(page, "PATCH", owner.id, `/api/issues/${seedFailIssue.id}`, { status_key: "done" });

    // Create a dedicated fast-response workflow (`todo -> in_progress -> done`) for `线上工单`.
    const incidentWfRes = await apiWrite<{ id: string; workflow?: { id: string } }>(page, "POST", owner.id, "/api/workflows", {
      name: "线上工单快响流",
      description: "省去中间门禁，快速止损闭环",
      steps: [
        { status_key: "todo", handler: { type: "none", id: null }, instructions: "", next_status_key: "in_progress", back_status_key: null },
        { status_key: "in_progress", handler: { type: "none", id: null }, instructions: "立即止损修复", next_status_key: "done", back_status_key: "todo" },
        { status_key: "done", handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null },
        { status_key: "cancelled", handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null },
      ],
    });
    const incidentWfId = incidentWfRes.workflow?.id ?? incidentWfRes.id;
    const project = await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/projects", { name: "结算平台稳定性" });

    // =========================================================================
    // 1. Settings -> 任务类型 (`/settings/issue-types`): built-in + custom type
    // =========================================================================
    await page.goto(`/${owner.slug}/settings/issue-types`);
    const typesList = page.getByRole("list", { name: t("issueTypeCfgNav") });
    await expect(typesList).toBeVisible();
    await expect(typesList.getByText("通用任务", { exact: true })).toBeVisible();
    await expect(typesList.getByText("缺陷", { exact: true })).toBeVisible();
    await expect(typesList.getByText("调研", { exact: true })).toBeVisible();

    await page.getByRole("button", { name: t("issueTypeCfgNew") }).click();
    const createTypeDialog = page.getByRole("dialog", { name: t("issueTypeCfgNew") });
    await createTypeDialog.getByLabel(t("issueTypeCfgNameLabel")).fill("线上工单");
    await createTypeDialog.getByLabel(t("issueTypeCfgKeyLabel")).fill("incident");
    await createTypeDialog.getByLabel(t("issueTypeCfgAssigneeLabel")).selectOption(`agent:${devAgentId}`);
    await createTypeDialog.getByLabel(t("issueTypeCfgWorkflowLabel")).selectOption(incidentWfId);
    await createTypeDialog.getByLabel(t("issueTypeCfgAcceptanceTemplateLabel")).fill("- 15 分钟内完成止损\n- 输出根因与防复发项");

    await createTypeDialog.getByRole("button", { name: t("issueTypeCfgFieldsAdd") }).click();
    const fieldRow = createTypeDialog.locator('[data-custom-field-row="0"]');
    await fieldRow.getByLabel(t("issueTypeCfgFieldName")).fill("影响等级");
    await fieldRow.getByLabel(t("issueTypeCfgFieldKey")).fill("impact_level");
    await fieldRow.getByLabel(t("issueTypeCfgFieldKind")).selectOption("select");
    await fieldRow.getByLabel(t("issueTypeCfgFieldOptions")).fill("P0, P1, P2");
    await fieldRow.getByText(t("issueTypeCfgFieldRequired"), { exact: true }).click();

    await createTypeDialog.getByRole("button", { name: t("save"), exact: true }).click();
    await expect(createTypeDialog).toBeHidden();
    await expect(typesList.getByText("线上工单", { exact: true })).toBeVisible();
    await expect(typesList.getByText("impact_level", { exact: true })).toBeVisible();
    await maybeShot(page, "v090_01_settings_issue_types.png");

    // =========================================================================
    // 2. Project Board: Dynamic Create Dialog, Multi-Type Badges & Type Filter
    // =========================================================================
    await page.goto(`/${owner.slug}/projects/${project.id}`);
    await page.getByRole("button", { name: t("issueNew"), exact: true }).click();
    const newIssueDialog = page.getByRole("dialog", { name: t("issueNew") });
    await newIssueDialog.getByLabel(t("issueTitle")).fill("结算回调 502 突增止损");
    await pickComposerChipById(newIssueDialog, "issueTypeFieldLabel", "incident");

    // Default assignee & acceptance template auto-prefilled from `线上工单`!
    await expect(newIssueDialog.getByRole("button", { name: t("issueAssignee"), exact: true })).toContainText("订单研发智能体");
    await expect(newIssueDialog.getByLabel(t("issueTypeCfgAcceptanceLabel"))).toHaveValue("- 15 分钟内完成止损\n- 输出根因与防复发项");

    // Required custom field validation blocks empty submit first.
    await newIssueDialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
    await expect(newIssueDialog.getByText(t("issueTypeCfgRequiredField", { name: "影响等级" }))).toBeVisible();

    await newIssueDialog.getByLabel("影响等级").selectOption("P0");
    await maybeShot(page, "v090_02_create_dynamic_issue_type.png");
    await newIssueDialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
    await expect(newIssueDialog).toBeHidden();

    // Also create a `缺陷` and a `调研` in the same project so all types coexist cleanly!
    await apiWrite(page, "POST", owner.id, "/api/issues", {
      title: "Safari 优惠券弹窗偶发白屏",
      project_id: project.id,
      priority: "high",
      issue_type_key: "bug",
      custom_fields: { repro_env: "macOS 15.2 / Safari 18", repro_steps: "1. 打开结算页\n2. 连续切换优惠券" },
    });
    await apiWrite(page, "POST", owner.id, "/api/issues", {
      title: "调研多活网关幂等去重方案",
      project_id: project.id,
      priority: "medium",
      issue_type_key: "research",
      custom_fields: { research_questions: "跨机房时钟漂移下的去重窗口设计", target_scope: "API Gateway + Redis" },
    });

    await page.reload();
    await expect(page.getByRole("link", { name: "结算回调 502 突增止损", exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "Safari 优惠券弹窗偶发白屏", exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "调研多活网关幂等去重方案", exact: true })).toBeVisible();
    await expect(page.locator('[data-issue-type="incident"]')).toContainText("线上工单");
    await expect(page.locator('[data-issue-type="bug"]')).toContainText("缺陷");
    await expect(page.locator('[data-issue-type="research"]')).toContainText("调研");
    await maybeShot(page, "v090_03_board_multi_type_cards.png");

    // Filter board by `缺陷` type -> only `Safari 优惠券弹窗偶发白屏` stays visible, then clear filter.
    await page.getByRole("button", { name: t("issueFilterButton"), exact: true }).click();
    const filterMenu = page.getByRole("dialog", { name: t("issueFilterButton") });
    await filterMenu.getByRole("button", { name: t("issueTypeFieldLabel"), exact: true }).click();
    await filterMenu.getByRole("button", { name: "缺陷", exact: true }).click();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("link", { name: "Safari 优惠券弹窗偶发白屏", exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "结算回调 502 突增止损", exact: true })).toBeHidden();
    await page.getByRole("button", { name: t("issueClearFilters") }).click();
    await expect(page.getByRole("link", { name: "结算回调 502 突增止损", exact: true })).toBeVisible();

    // =========================================================================
    // 3. Issue Detail: Owner vs Executor + Summon Collaboration + Run Receipt
    // =========================================================================
    await page.getByRole("link", { name: "结算回调 502 突增止损", exact: true }).click();
    const ownerSelect = page.getByRole("button", { name: t("issueOwnerLabel"), exact: true });
    await expect(ownerSelect).toBeVisible();
    await chooseIssueProperty(page, "issueOwnerLabel", `${bob.name} ${bob.email}`);
    await expect(ownerSelect).toBeEnabled();
    await expect(ownerSelect).toHaveText(bob.name);

    // Custom fields stay in the sidebar. The workflow source is in the expanded handoff section.
    await expect(page.getByLabel("影响等级")).toHaveValue("P0");
    await page.getByRole("button", { name: t("handoffSwimlaneHeading"), exact: true }).click();
    await expect(page.getByText(t("workflowSourceIssueType", { name: "线上工单" }))).toBeVisible();
    const handoffRegion = page.getByRole("region", { name: t("handoffSwimlaneHeading") });
    await expect(handoffRegion).toBeVisible();
    await expect(handoffRegion.getByText("审核中")).toBeHidden();

    // Summon `安全审计智能体` (`auditAgent`) into an independent task-linked chat!
    await page.getByRole("button", { name: t("summonSectionHeading"), exact: true }).click();
    const summonRegion = page.getByRole("region", { name: t("summonSectionHeading") });
    await summonRegion.getByRole("button", { name: t("summonOpenButton") }).click();
    const summonDialog = page.getByRole("dialog", { name: t("summonOpenButton") });
    await summonDialog.getByLabel(t("summonTargetLabel")).selectOption(`agent:${auditAgentId}`);

    // Dispatch readiness preview shows runtime + model + the last failure reason in the reader language, without the repeated "run failed" lead-in.
    await expect(summonDialog.getByText(/Mac-Studio-Prod.*Claude.*claude-sonnet-4-6/u)).toBeVisible();
    await expect(
      summonDialog.getByText(
        t("agentHealthLastFailure", { reason: "上游模型额度不足或账单受限" }),
      ),
    ).toBeVisible();

    await summonDialog.getByLabel(t("summonPromptLabel")).fill("请协助审查本次 502 止损补丁是否引入签名校验绕过风险。");
    await summonDialog.getByRole("button", { name: t("summonSubmit") }).click();
    await expect(summonDialog).toBeHidden();

    // Verify independent summon session & run links appear, AND issue owner + assignee did NOT get overwritten!
    await expect(summonRegion.getByRole("link", { name: t("summonOpenChat") })).toBeVisible();
    const summonRunLink = summonRegion.getByRole("link", { name: t("summonOpenRun") });
    await expect(summonRunLink).toBeVisible();
    await expect(summonRunLink).toHaveAttribute("href", /\/chats\/.+\?run=/u);
    await expect(page.getByRole("link", { name: /召唤了.*安全审计智能体.*开启独立协作会话/u })).toBeVisible();
    await expect(ownerSelect).toHaveText(bob.name);
    await expect(page.getByRole("button", { name: t("issueAssignee"), exact: true })).toHaveText("订单研发智能体");
    await page.evaluate(() => window.scrollTo(0, 0));
    await maybeShot(page, "v090_04a_issue_owner_summon_swimlane.png");

    // Post an `@mention` comment to `安全审计智能体` -> verify Run Receipt callout (proving chat summon doesn't block issue mention)!
    const commentBox = page.getByLabel(t("issueCommentBody"));
    await commentBox.fill("@安全");
    const mentionList = page.getByRole("listbox", { name: t("mentionActors") });
    await expect(mentionList.getByRole("option", { name: /安全审计智能体/u })).toBeVisible();
    // `fill` adds the text with no key event, as an input method does. The caret still lands after the name.
    await commentBox.press("Enter");
    await commentBox.type(" 请在任务流内留存一份正式的验签结论。");
    await expect(commentBox).toHaveValue("@安全审计智能体  请在任务流内留存一份正式的验签结论。");
    await page.getByRole("button", { name: t("issueSend"), exact: true }).click();

    await expect(page.getByText(`${t("commentReceiptTriggered")} · 安全审计智能体`)).toBeVisible();
    await expect(page.getByRole("link", { name: t("commentReceiptOpenRun") })).toBeVisible();
    await maybeShot(page, "v090_04_issue_owner_summon_and_receipt.png");

    // =========================================================================
    // 4. Agent Detail: 1-Click Smoke Check (`执行自检`) + Chat-Scoped Run Link
    // =========================================================================
    await page.goto(`/${owner.slug}/agents/${devAgentId}`);
    await page.getByRole("button", { name: t("moreActions"), exact: true }).click();
    const smokeBtn = page.getByRole("menuitem", { name: t("agentSmokeTestButton"), exact: true });
    await expect(smokeBtn).toBeEnabled();
    await smokeBtn.click();

    await expect(page.getByText(t("agentSmokeStarted"))).toBeVisible();
    const openSmokeChat = page.getByRole("link", { name: t("agentSmokeOpenChat") });
    const openSmokeRun = page.getByRole("link", { name: t("agentSmokeOpenRun") });
    await expect(openSmokeChat).toBeVisible();
    await expect(openSmokeRun).toBeVisible();
    await expect(openSmokeRun).toHaveAttribute("href", /\/chats\/.+\?run=/u);
    await maybeShot(page, "v090_05_agent_smoke_test.png");

    // Clicking "查看自检运行" navigates to the visibility-checked smoke chat with `?run=` and opens RunLogModal (no 404!).
    await openSmokeRun.click();
    await expect(page).toHaveURL(/\/chats\/.+\?run=/u);
    await expect(page.getByRole("dialog")).toBeVisible();
  } finally {
    await memberContext.close();
  }
});
