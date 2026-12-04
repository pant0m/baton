import fs from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { switchIssueLayout, workspace, write } from "./support/work";

async function apiWrite<T>(
  page: Page,
  method: "POST" | "PATCH" | "PUT",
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
  const dir = process.env.BATON_SWIMLANE_SHOT_DIR;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(dir, name) });
}

test.use({ viewport: { width: 1440, height: 920 }, deviceScaleFactor: 2 });

test("same-task swimlanes E2E: parent-task horizontal board swimlanes, cross-column lineage highlight, saved swimlane view & issue role handoff swimlane", async ({ page, browser, baseURL }) => {
  test.setTimeout(35_000);
  const owner = await workspace(page);
  const meOwner = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };
  const reviewerContext = await browser.newContext({ baseURL });
  const reviewerPage = await reviewerContext.newPage();
  try {
    const reviewer = await joinAsMember(reviewerPage, owner);

    // Register an online runtime & coding agent so workflow handoffs involve Member, Agent, and Reviewer lanes.
    const tokenRes = await apiWrite<{ token: string }>(page, "POST", owner.id, "/api/tokens", { name: "swimlane-e2e-daemon" });
    const regRes = await page.request.post("/api/daemon/register", {
      headers: { Authorization: `Bearer ${tokenRes.token}`, "X-Workspace-ID": owner.id },
      data: {
        machine_id: "e2e-swimlane-mac",
        machine_name: "MacBook-Swimlane",
        boot_id: "55555555-5555-4555-8555-555555555555",
        daemon_secret: "e2e-swimlane-secret-1234567890abcdef12",
        runtimes: [{ cli_kind: "codex", cli_version: "0.114.0", max_concurrency: 2 }],
      },
    });
    expect(regRes.ok(), await regRes.text()).toBe(true);
    const regBody = await regRes.json() as { runtimes: Array<{ id: string; cli_kind: string }> };
    const codexRt = regBody.runtimes[0]!;

    const devAgentRes = await apiWrite<{ id?: string; agent?: { id: string } }>(page, "POST", owner.id, "/api/agents", {
      name: "支付研发智能体",
      runtime_id: codexRt.id,
      model: "gpt-5.4",
      description: "负责后端代码实现",
    });
    const devAgentId = devAgentRes.agent?.id ?? devAgentRes.id!;

    // Create a custom workflow (`todo -> in_progress [Agent] -> in_review [Reviewer] -> done`) and set it as default.
    const createdWf = await apiWrite<{ id: string; workflow?: { id: string } }>(page, "POST", owner.id, "/api/workflows", {
      name: "研发审核闭环流",
      description: "研发到审核标准流",
      steps: [
        { status_key: "todo", handler: { type: "none", id: null }, instructions: "", next_status_key: "in_progress", back_status_key: null },
        { status_key: "in_progress", handler: { type: "agent", id: devAgentId }, instructions: "完成开发交付", next_status_key: "in_review", back_status_key: "todo" },
        { status_key: "in_review", requires_review: true, handler: { type: "member", id: reviewer.id }, instructions: "代码与逻辑复核", next_status_key: "done", back_status_key: "in_progress" },
        { status_key: "done", handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null },
        { status_key: "cancelled", handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null },
      ],
    });
    const wfId = createdWf.workflow?.id ?? createdWf.id;
    await apiWrite(page, "POST", owner.id, `/api/workflows/${wfId}/default`, {});
    const proj = await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/projects", { name: "支付重构专项" });
    await apiWrite(page, "PUT", owner.id, `/api/projects/${proj.id}/workflow`, { workflow_id: wfId });

    // 1. Seed a Parent Task + 3 Subtasks across different statuses + 1 Standalone Task.
    const parentIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "支付中心重构总任务",
      priority: "high",
      status_key: "in_progress",
      project_id: proj.id,
      assignee: { type: "member", id: meOwner.user.id },
    });
    const subTodo = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "编写结算对账任务",
      priority: "medium",
      status_key: "todo",
      project_id: proj.id,
      parent_id: parentIssue.id,
    });
    const subReview = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "接入回调验签模块",
      priority: "high",
      status_key: "todo",
      project_id: proj.id,
      parent_id: parentIssue.id,
    });
    // Move subReview through in_progress -> in_review (with review summary) so it sits in `in_review` AND builds real handoff history!
    await apiWrite(page, "POST", owner.id, `/api/issues/${subReview.id}/move`, {
      status_key: "in_progress",
      before_id: null,
      after_id: null,
    });
    await apiWrite(page, "POST", owner.id, `/api/issues/${subReview.id}/move`, {
      status_key: "in_review",
      before_id: null,
      after_id: null,
      review_summary: "第一版回调验签已完成，请审核。",
    });
    // Reviewer returns round 1 back to `in_progress`, then owner submits round 2 back to `in_review`!
    const reviewsRes = await (await reviewerPage.request.get(`/api/issues/${subReview.id}/reviews`, {
      headers: { "X-Workspace-ID": owner.id },
    })).json() as { reviews: Array<{ id: string; state: string }> };
    const pendingReview = reviewsRes.reviews.find(r => r.state === "pending")!;
    await apiWrite(reviewerPage, "POST", owner.id, `/api/issues/${subReview.id}/reviews/${pendingReview.id}/decision`, {
      state: "returned",
      back_status_key: "in_progress",
      reason: "需要补充重放攻击时间戳校验",
    });
    await apiWrite(page, "POST", owner.id, `/api/issues/${subReview.id}/move`, {
      status_key: "in_review",
      before_id: null,
      after_id: null,
      review_summary: "已补充 5 分钟防重放窗口校验，请复审。",
    });

    const subDone = await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/issues", {
      title: "初始化支付流水表",
      priority: "low",
      status_key: "todo",
      project_id: proj.id,
      parent_id: parentIssue.id,
    });
    await apiWrite(page, "POST", owner.id, `/api/issues/${subDone.id}/move`, {
      status_key: "in_review",
      before_id: null,
      after_id: null,
      review_summary: "支付流水表迁移脚本已完成验证。",
    });
    const subDoneReviews = await (await reviewerPage.request.get(`/api/issues/${subDone.id}/reviews`, {
      headers: { "X-Workspace-ID": owner.id },
    })).json() as { reviews: Array<{ id: string; state: string }> };
    const subDonePending = subDoneReviews.reviews.find(r => r.state === "pending")!;
    await apiWrite(reviewerPage, "POST", owner.id, `/api/issues/${subDone.id}/reviews/${subDonePending.id}/decision`, {
      state: "approved",
      reason: "表结构与索引验收通过",
    });
    await apiWrite(page, "POST", owner.id, "/api/issues", {
      title: "修复页脚版权年份",
      priority: "low",
      status_key: "todo",
    });

    // 2. Verify Flat Board lineage pills & cross-column hover highlight.
    await page.goto(`/${owner.slug}/issues`);
    await expect(page.getByRole("link", { name: "支付中心重构总任务" })).toBeVisible();
    await expect(page.getByRole("link", { name: "接入回调验签模块" })).toBeVisible();

    const lineagePills = page.locator(`[data-parent-lineage="${parentIssue.identifier}"]`);
    await expect(lineagePills).toHaveCount(3);

    const subReviewCard = page.locator(`[data-issue-id="${subReview.id}"]`);
    const parentCard = page.locator(`[data-issue-id="${parentIssue.id}"]`);
    await subReviewCard.hover();
    await expect(parentCard).toHaveAttribute("data-family-highlighted", "true");
    await expect(subReviewCard).toHaveAttribute("data-family-highlighted", "true");

    // 3. Switch to `泳道` (`swimlane`) view and verify horizontal Parent-Task Swimlane + Saved View round-trip.
    await switchIssueLayout(page, "issueSwimlaneView");
    const swimlaneRegion = page.getByRole("region", { name: t("swimlaneBoardLabel") });
    await expect(swimlaneRegion).toBeVisible();

    const parentSwimlane = page.locator(`[data-swimlane-id="parent:${parentIssue.id}"]`);
    await expect(parentSwimlane).toBeVisible();
    await expect(parentSwimlane.getByText(t("issueParentBadge"))).toBeVisible();
    await expect(parentSwimlane.getByRole("link", { name: "编写结算对账任务" })).toBeVisible();
    await expect(parentSwimlane.getByRole("link", { name: "接入回调验签模块" })).toBeVisible();
    await expect(parentSwimlane.getByRole("link", { name: "初始化支付流水表" })).toBeVisible();

    const standaloneSwimlane = page.locator('[data-swimlane-id="standalone"]');
    await expect(standaloneSwimlane.getByRole("link", { name: "修复页脚版权年份" })).toBeVisible();

    await maybeShot(page, "swimlane_01_board_parent_lanes.png");

    // Save as a `swimlane` Saved View (`POST /api/issue-views`), switch to Board, then re-open the saved view.
    await page.getByRole("button", { name: t("viewMenu"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("viewSave"), exact: true }).click();
    const saveDialog = page.getByRole("dialog", { name: t("viewSaveTitle"), exact: true });
    await saveDialog.getByLabel(t("viewName"), { exact: true }).fill("主任务全局泳道");
    await saveDialog.getByRole("button", { name: t("save"), exact: true }).click();
    await expect(saveDialog).toBeHidden();

    await switchIssueLayout(page, "issueBoardView");
    await expect(page.getByRole("region", { name: t("swimlaneBoardLabel") })).toBeHidden();

    await page.getByRole("button", { name: t("viewMenuModified", { name: "主任务全局泳道" }), exact: true }).click();
    await page.getByRole("menuitemradio", { name: "主任务全局泳道", exact: true }).click();
    await expect(page.getByRole("region", { name: t("swimlaneBoardLabel") })).toBeVisible();

    // Move `subTodo` inside the swimlane from Todo -> In Progress.
    await parentSwimlane.getByRole("button", { name: t("issueContextMenu", { name: subTodo.identifier }) }).click();
    await page.getByRole("menuitem", { name: t("issueActionMove"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("issueMoveToTop", { status: t("statusInProgress") }) }).click();
    const inProgressCell = parentSwimlane.locator(`[data-swimlane-cell="parent:${parentIssue.id}:in_progress"]`);
    await expect(inProgressCell.getByRole("link", { name: "编写结算对账任务" })).toBeVisible();

    // 4. Open `subReview` Issue Detail Page and verify the Cross-Status Role Handoff Swimlane!
    await parentSwimlane.getByRole("link", { name: "接入回调验签模块" }).click();
    await page.getByRole("button", { name: t("handoffSwimlaneHeading"), exact: true }).click();
    const handoffSection = page.getByRole("region", { name: t("handoffSwimlaneHeading") });
    await expect(handoffSection).toBeVisible();
    await expect(handoffSection.getByText(t("handoffStatsVisits", { count: 5 }))).toBeVisible();
    await expect(handoffSection.getByText(t("handoffStatsReturns", { count: 1 }))).toBeVisible();
    await expect(handoffSection.locator('[data-handoff-planned="done"]')).toBeVisible();
    await expect(handoffSection.locator('[data-handoff-planned="cancelled"]')).toHaveCount(0);

    // Click visit #3 (Round 1 returned review) to open the detail bar and verify the return reason is shown!
    await handoffSection.locator('[data-handoff-visit="3"]').click();
    await expect(handoffSection.getByRole("region", { name: t("handoffDetailLabel") })).toContainText("需要补充重放攻击时间戳校验");

    await maybeShot(page, "swimlane_02_issue_role_handoff.png");
  } finally {
    await reviewerContext.close();
  }
});
