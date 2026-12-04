import { createApiClient, createMemoryStorage, workPrefixes } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, click, me, setup, workspace } from "../test-support";
import { currentLayoutPressed, issue, mountIssues, project, switchLayout } from "./issue-test-support";
import { IssuePage } from "./issue-page";
import { IssuesPage } from "./issues-page";

const baseDate = "2026-12-01T08:00:00Z";
const aliceId = "12345678-aaaa-4aaa-aaaa-123456789abc";

test("board and list views show parent lineage pills and highlight same-task family across status columns", async () => {
  const parentTask = issue(10, "todo", {
    title: "支付重构总任务",
    sub_issue_count: 2,
    sub_issue_done_count: 1,
  });
  const childReview = {
    ...issue(11, "review", { title: "实现回调签名校验" }),
    parent_id: parentTask.id,
  };
  const childDone = {
    ...issue(12, "done", { title: "初始化支付表" }),
    parent_id: parentTask.id,
  };
  const unrelatedTodo = issue(20, "todo", { title: "独立样式微调" });

  const { container } = mountIssues(<IssuesPage />, {
    issues: [parentTask, childReview, childDone, unrelatedTodo],
    defaultKeys: ["todo", "review", "done"],
  });

  await screen.findByRole("link", { name: "支付重构总任务" });
  await screen.findByRole("link", { name: "实现回调签名校验" });
  await screen.findByRole("link", { name: "初始化支付表" });

  // Subtask cards render clickable parent lineage pills in flat board view.
  await waitFor(() => expect(container.querySelectorAll('[data-parent-lineage="ACM-10"]').length).toBe(2));
  const lineageLinks = container.querySelectorAll('[data-parent-lineage="ACM-10"]');
  expect(lineageLinks[0]?.textContent).toContain("ACM-10");
  expect(lineageLinks[0]?.textContent).toContain("支付重构总任务");

  // Hovering one subtask highlights the parent and all sibling subtasks across columns.
  const reviewCard = container.querySelector<HTMLElement>(`[data-issue-id="${childReview.id}"]`);
  const parentCard = container.querySelector<HTMLElement>(`[data-issue-id="${parentTask.id}"]`);
  const doneCard = container.querySelector<HTMLElement>(`[data-issue-id="${childDone.id}"]`);
  const soloCard = container.querySelector<HTMLElement>(`[data-issue-id="${unrelatedTodo.id}"]`);
  if (!reviewCard || !parentCard || !doneCard || !soloCard) {
    throw new Error("Expected issue cards in DOM");
  }

  fireEvent.mouseEnter(reviewCard);
  expect(parentCard.dataset.familyHighlighted).toBe("true");
  expect(reviewCard.dataset.familyHighlighted).toBe("true");
  expect(doneCard.dataset.familyHighlighted).toBe("true");
  expect(soloCard.dataset.familyHighlighted).toBeUndefined();

  fireEvent.mouseLeave(reviewCard);
  expect(parentCard.dataset.familyHighlighted).toBeUndefined();
});

test("swimlane view groups parent and subtasks into one horizontal track, fetches filtered-out parents, and moves subtasks across statuses", async () => {
  const storage = createMemoryStorage();
  const hiddenParent = {
    ...issue(50, "review", {
      title: "跨状态订单史诗",
      sub_issue_count: 2,
      sub_issue_done_count: 1,
    }),
    attachments: [],
  };
  let childTodo = {
    ...issue(51, "todo", { title: "订单创建接口" }),
    parent_id: hiddenParent.id,
  };
  const childDone = {
    ...issue(52, "done", { title: "订单表结构" }),
    parent_id: hiddenParent.id,
  };
  const soloTask = issue(60, "todo", { title: "修改关于页链接" });

  const { writes, container, unmount } = mountIssues(<IssuesPage />, {
    storage,
    // Simulate a filter where only the subtasks and solo task match column queries, while hiddenParent is fetched by ID.
    issues: [childTodo, childDone, soloTask],
    defaultKeys: ["todo", "review", "done"],
    respond: (url, method) => {
      if (method === "GET" && url.pathname === `/api/issues/${hiddenParent.id}`) {
        return Response.json(hiddenParent);
      }
      if (method === "POST" && url.pathname === `/api/issues/${childTodo.id}/move`) {
        childTodo = { ...childTodo, status_key: "review", revision: childTodo.revision + 1 };
        return Response.json({ ...childTodo, rebalanced: false });
      }
      if (method === "GET" && url.pathname === "/api/issues") {
        const status = url.searchParams.get("status_key");
        const all = [childTodo, childDone, soloTask].filter(item => item.status_key === status);
        return Response.json({ issues: all, next_cursor: null });
      }
    },
  });

  await screen.findByRole("link", { name: "订单创建接口" });
  await switchLayout("issueSwimlaneView");

  const swimlaneBoard = within(await screen.findByRole("region", { name: t("swimlaneBoardLabel") }));
  // Missing parent ACM-50 is resolved and displayed in the horizontal swimlane header.
  expect(await swimlaneBoard.findByRole("link", { name: "跨状态订单史诗" })).toBeTruthy();

  const parentLane = container.querySelector<HTMLElement>(`[data-swimlane-id="parent:${hiddenParent.id}"]`);
  const standaloneLane = container.querySelector<HTMLElement>('[data-swimlane-id="standalone"]');
  if (!parentLane || !standaloneLane) {
    throw new Error("Expected both parent and standalone swimlanes");
  }

  expect(within(parentLane).getByRole("link", { name: "订单创建接口" })).toBeTruthy();
  expect(within(parentLane).getByRole("link", { name: "订单表结构" })).toBeTruthy();
  expect(within(standaloneLane).getByRole("link", { name: "修改关于页链接" })).toBeTruthy();

  // Move ACM-51 from Todo -> Review inside the swimlane via its card menu.
  click(t("issueContextMenu", { name: "ACM-51" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueActionMove") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("issueMoveToTop", { status: "Review" }) }));

  await waitFor(() => expect(writes.some(w => w.path === `/api/issues/${childTodo.id}/move`)).toBe(true));
  const reviewCell = parentLane.querySelector<HTMLElement>(`[data-swimlane-cell="parent:${hiddenParent.id}:review"]`);
  expect(reviewCell).toBeTruthy();
  await waitFor(() => expect(within(reviewCell!).getByRole("link", { name: "订单创建接口" })).toBeTruthy());

  // Collapse and expand the parent swimlane.
  const collapseBtn = within(parentLane).getByRole("button", {
    name: t("swimlaneCollapseLane", { name: "ACM-50 · 跨状态订单史诗" }),
  });
  fireEvent.click(collapseBtn);
  expect(within(parentLane).queryByRole("link", { name: "订单创建接口" })).toBeNull();

  const expandBtn = within(parentLane).getByRole("button", {
    name: t("swimlaneExpandLane", { name: "ACM-50 · 跨状态订单史诗" }),
  });
  fireEvent.click(expandBtn);
  expect(await within(parentLane).findByRole("link", { name: "订单创建接口" })).toBeTruthy();

  // Verify `swimlane` view selection persists across remounts.
  unmount();
  mountIssues(<IssuesPage />, {
    storage,
    issues: [childTodo, childDone, soloTask],
    defaultKeys: ["todo", "review", "done"],
    respond: (url, method) => {
      if (method === "GET" && url.pathname === `/api/issues/${hiddenParent.id}`) {
        return Response.json(hiddenParent);
      }
    },
  });
  await screen.findByRole("region", { name: t("swimlaneBoardLabel") });
  expect(await currentLayoutPressed("issueSwimlaneView")).toBe("true");
});

test("IssuePage renders cross-status role handoff swimlane with forward, return rework, and interactive run detail", async () => {
  const issueUuid = "22222222-2222-4222-8222-222222222222";
  const record = {
    ...issue(42, "review", {
      project_id: project.id,
      title: "网关限流中间件",
      assignee: { type: "member", id: aliceId },
    }),
    id: issueUuid,
    attachments: [],
  };

  const fetch = vi.fn<typeof globalThis.fetch>(async (input) => {
    const url = new URL(String(input));
    const path = url.pathname;
    if (path === "/api/auth/me") {
      return Response.json({ ...me, workspaces: [{ ...workspace, role: "owner" }] });
    }
    if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (path === "/api/agents/workload") return Response.json({ agents: [] });
    if (path === "/api/labels") return Response.json({ labels: [] });
    if (path === "/api/members") {
      return Response.json({
        members: [{ user_id: aliceId, name: "Alice Reviewer", email: "alice@example.test", role: "member" }],
      });
    }
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/projects/atlas") return Response.json(project);
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/statuses") {
      return Response.json({
        statuses: [
          { key: "todo", name: "Todo", category: "unstarted", position: 0, color: "#94a3b8", is_builtin: true },
          { key: "in_progress", name: "In Progress", category: "started", position: 1, color: "#3b82f6", is_builtin: true },
          { key: "review", name: "Review", category: "started", position: 2, color: "#f59e0b", is_builtin: false },
          { key: "done", name: "Done", category: "done", position: 3, color: "#10b981", is_builtin: true },
        ],
      });
    }
    if (path === "/api/workflows") {
      return Response.json({
        workflows: [{
          id: "custom",
          name: "Custom",
          description: "",
          is_default: true,
          created_by: null,
          created_at: baseDate,
          updated_at: baseDate,
          steps: [
            { status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: "in_progress", back_status_key: null, effective_next_status_key: "in_progress" },
            { status_key: "in_progress", position: 1, handler: { type: "agent", id: activeAgent.id }, instructions: "", next_status_key: "review", back_status_key: "todo", effective_next_status_key: "review" },
            { status_key: "review", requires_review: true, position: 2, handler: { type: "member", id: aliceId }, instructions: "", next_status_key: "done", back_status_key: "in_progress", effective_next_status_key: "done" },
            { status_key: "done", position: 3, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
          ],
        }],
      });
    }
    if (path === `/api/issues/${issueUuid}` || path === `/api/issues/${record.identifier}`) {
      return Response.json(record);
    }
    if (path === `/api/issues/${issueUuid}/usage`) {
      return Response.json({
        totals: { run_count: 1, retry_count: 0, input_tokens: 100, output_tokens: 50, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 150, cost_usd: 0.01, cost_missing_runs: 0 },
        by_agent: [],
      });
    }
    if (path === `/api/issues/${issueUuid}/runs`) {
      if (url.searchParams.get("status")) return Response.json({ runs: [] });
      return Response.json({
        runs: [{
          id: "run-step-2",
          workspace_id: workspace.id,
          scope: "issue",
          issue_id: issueUuid,
          chat_id: null,
          squad_id: null,
          agent_id: activeAgent.id,
          runtime_id: activeAgent.runtime_id,
          trigger_kind: "workflow",
          triggered_by_type: "member",
          triggered_by_id: aliceId,
          status: "completed",
          attempt: 1,
          retry_of_run_id: null,
          route_index: 0,
          routed_from_run_id: null,
          route_reason: "",
          effective_model: "claude-sonnet-4-5",
          failure_kind: "",
          failure_message: "",
          branch_name: "",
          pr_url: "",
          claimed_at: "2026-12-01T08:05:01Z",
          started_at: "2026-12-01T08:05:02Z",
          finished_at: "2026-12-01T08:19:00Z",
          last_heartbeat_at: "2026-12-01T08:19:00Z",
          created_at: "2026-12-01T08:05:01Z",
          updated_at: "2026-12-01T08:19:00Z",
        }],
        next_cursor: null,
      });
    }
    if (path === `/api/issues/${issueUuid}/activities`) {
      return Response.json({
        activities: [
          {
            id: "00000000-0000-4000-8000-000000000011",
            issue_id: issueUuid,
            actor: { type: "member", id: aliceId },
            action: "created",
            details: {},
            created_at: "2026-12-01T08:00:00Z",
          },
          {
            id: "00000000-0000-4000-8000-000000000012",
            issue_id: issueUuid,
            actor: { type: "member", id: aliceId },
            action: "status_changed",
            details: { from: "todo", to: "in_progress", handoff: { type: "agent", id: activeAgent.id, from: null } },
            created_at: "2026-12-01T08:05:00Z",
          },
          {
            id: "00000000-0000-4000-8000-000000000013",
            issue_id: issueUuid,
            actor: { type: "agent", id: activeAgent.id },
            action: "status_changed",
            details: { from: "in_progress", to: "review", handoff: { type: "member", id: aliceId, from: { type: "agent", id: activeAgent.id } } },
            created_at: "2026-12-01T08:20:00Z",
          },
          {
            id: "00000000-0000-4000-8000-000000000014",
            issue_id: issueUuid,
            actor: { type: "member", id: aliceId },
            action: "review_returned",
            details: { review_id: "rev-1", round_no: 1, reviewer_id: aliceId, reason: "补齐速率限制边界测试" },
            created_at: "2026-12-01T08:30:00Z",
          },
          {
            id: "00000000-0000-4000-8000-000000000015",
            issue_id: issueUuid,
            actor: { type: "member", id: aliceId },
            action: "status_changed",
            details: { from: "review", to: "in_progress", handoff: { type: "agent", id: activeAgent.id, from: { type: "member", id: aliceId } } },
            created_at: "2026-12-01T08:30:00Z",
          },
          {
            id: "00000000-0000-4000-8000-000000000016",
            issue_id: issueUuid,
            actor: { type: "agent", id: activeAgent.id },
            action: "status_changed",
            details: { from: "in_progress", to: "review", handoff: { type: "member", id: aliceId, from: { type: "agent", id: activeAgent.id } } },
            created_at: "2026-12-01T08:50:00Z",
          },
        ],
      });
    }
    if (path === `/api/issues/${issueUuid}/comments`) return Response.json({ comments: [] });
    if (path === `/api/issues/${issueUuid}/dependencies`) return Response.json({ waiting_on: [], blocking: [] });
    if (path === `/api/issues/${issueUuid}/attachments`) return Response.json({ attachments: [] });
    if (path === `/api/issues/${issueUuid}/reviews`) return Response.json({ reviews: [] });
    return Response.json({});
  });

  const api = createApiClient({ baseUrl: "https://api.example.test", fetch });
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}><IssuePage issue={record.identifier} /></WorkspaceGuard></AuthGuard>, {
    api,
    cachedMe: { ...me, workspaces: [{ ...workspace, role: "owner" }] },
  });

  fireEvent.click(await screen.findByRole("button", { name: t("handoffSwimlaneHeading") }));
  const handoffSection = within(await screen.findByRole("region", { name: t("handoffSwimlaneHeading") }));
  expect(await handoffSection.findByText(t("handoffStatsVisits", { count: 5 }))).toBeTruthy();
  expect(handoffSection.getByText(t("handoffStatsReturns", { count: 1 }))).toBeTruthy();
  expect(handoffSection.getByText(t("handoffPlannedBadge"))).toBeTruthy();

  // Click visit #2 (In Progress with run-step-2) to inspect linked run details.
  const visit2 = handoffSection.getByRole("button", { name: /#2/u });
  fireEvent.click(visit2);
  const detailRegion = within(handoffSection.getByRole("region", { name: t("handoffDetailLabel") }));
  expect(detailRegion.getByText("claude-sonnet-4-5")).toBeTruthy();
  expect(detailRegion.getByRole("link", { name: t("handoffOpenRun") })).toBeTruthy();

  // Click visit #3 (Review round 1 returned) to inspect return reason.
  const visit3 = handoffSection.getByRole("button", { name: /#3/u });
  fireEvent.click(visit3);
  expect(handoffSection.getByText(/补齐速率限制边界测试/u)).toBeTruthy();
});

test("swimlane resolves 4-level ancestor chains across 3 missing hops, exposes empty type-only columns, and re-renders when card fields update without changing status", async () => {
  const rootEpic = {
    ...issue(100, "todo", { title: "四层架构根史诗", sub_issue_count: 1, sub_issue_done_count: 0 }),
    attachments: [],
  };
  const level2 = {
    ...issue(101, "todo", { title: "二级模块拆解", parent_id: rootEpic.id, sub_issue_count: 1 }),
    attachments: [],
  };
  const level3 = {
    ...issue(102, "todo", { title: "三级特性包", parent_id: level2.id, sub_issue_count: 1 }),
    attachments: [],
  };
  let leafBug = {
    ...issue(103, "todo", {
      title: "四级叶子缺陷初始标题",
      parent_id: level3.id,
      issue_type_key: "bug",
      priority: "low",
    }),
  };

  const statusesWithTriage = [
    { key: "todo", name: "Todo", category: "unstarted", position: 0, is_builtin: true, color: "#64748b" },
    { key: "triage", name: "Triage", category: "started", position: 1, is_builtin: false, color: "#ec4899" },
    { key: "done", name: "Done", category: "done", position: 2, is_builtin: true, color: "#10b981" },
    { key: "cancelled", name: "Cancelled", category: "closed", position: 3, is_builtin: true, color: "#71717a" },
  ];

  const { writes, container, client } = mountIssues(<IssuesPage />, {
    // Only leafBug is in the board column results; L3 -> L2 -> L1 must be fetched across 3 hops.
    issues: [leafBug],
    respond: (url, method) => {
      if (method === "GET" && url.pathname === "/api/statuses") {
        return Response.json({ statuses: statusesWithTriage });
      }
      if (method === "GET" && url.pathname === "/api/workflows") {
        return Response.json({
          workflows: [
            {
              id: "default",
              name: "Default",
              description: "",
              is_default: true,
              created_by: null,
              created_at: baseDate,
              updated_at: baseDate,
              steps: [
                { status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
                { status_key: "done", position: 1, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
                { status_key: "cancelled", position: 2, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
              ],
            },
            {
              id: "wf-bug",
              name: "Bug Triage",
              description: "",
              is_default: false,
              created_by: null,
              created_at: baseDate,
              updated_at: baseDate,
              steps: [
                { status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
                { status_key: "triage", position: 1, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
                { status_key: "done", position: 2, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
                { status_key: "cancelled", position: 3, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null },
              ],
            },
          ],
        });
      }
      if (method === "GET" && url.pathname === "/api/issue-types") {
        return Response.json({
          issue_types: [
            { id: "type-task", key: "task", name: "Task", color: "#64748b", icon: "task", description: "", default_assignee: null, workflow_id: null, acceptance_template: "", fields: [], is_builtin: true, position: 0, created_at: baseDate, updated_at: baseDate },
            { id: "type-bug", key: "bug", name: "Defect", color: "#dc2626", icon: "bug", description: "", default_assignee: null, workflow_id: "wf-bug", acceptance_template: "", fields: [], is_builtin: true, position: 1, created_at: baseDate, updated_at: baseDate },
          ],
        });
      }
      if (method === "GET" && url.pathname === `/api/issues/${level3.id}`) return Response.json(level3);
      if (method === "GET" && url.pathname === `/api/issues/${level2.id}`) return Response.json(level2);
      if (method === "GET" && url.pathname === `/api/issues/${rootEpic.id}`) return Response.json(rootEpic);
      if (method === "POST" && url.pathname === `/api/issues/${leafBug.id}/move`) {
        leafBug = { ...leafBug, status_key: "triage", revision: leafBug.revision + 1 };
        return Response.json({ ...leafBug, rebalanced: false });
      }
      if (method === "GET" && url.pathname === "/api/issues") {
        const status = url.searchParams.get("status_key");
        return Response.json({ issues: leafBug.status_key === status ? [leafBug] : [], next_cursor: null });
      }
    },
  });

  // Empty type-only "Triage" column is immediately visible on the unfiltered Board.
  await screen.findByRole("link", { name: "四级叶子缺陷初始标题" });
  expect(screen.getByRole("region", { name: "Triage" })).toBeTruthy();

  // Switch to Swimlane view: 4-level ancestor chain resolves leafBug under parent:id-100 ("四层架构根史诗").
  await switchLayout("issueSwimlaneView");
  const swimlaneBoard = within(await screen.findByRole("region", { name: t("swimlaneBoardLabel") }));
  expect(await swimlaneBoard.findByRole("link", { name: "四层架构根史诗" })).toBeTruthy();
  const rootLane = container.querySelector<HTMLElement>(`[data-swimlane-id="parent:${rootEpic.id}"]`);
  expect(rootLane).toBeTruthy();
  expect(container.querySelector('[data-swimlane-header="triage"]')).toBeTruthy();

  // Refetching leafBug with updated title & priority WITHOUT bumping revision or changing status re-renders immediately.
  leafBug = { ...leafBug, title: "四级叶子缺陷更新后标题", priority: "urgent" };
  await client.invalidateQueries({ queryKey: workPrefixes.issues(workspace.id) });
  expect(await within(rootLane!).findByRole("link", { name: "四级叶子缺陷更新后标题" })).toBeTruthy();
  expect(within(rootLane!).getByText(t("issuePriorityUrgent"))).toBeTruthy();

  // Move leafBug into the type-only "Triage" status via its move menu.
  click(t("issueContextMenu", { name: "ACM-103" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueActionMove") }));
  fireEvent.click(screen.getByRole("menuitem", { name: t("issueMoveToTop", { status: "Triage" }) }));
  await waitFor(() => expect(writes.some(w => w.path === `/api/issues/${leafBug.id}/move`)).toBe(true));
  const triageCell = rootLane!.querySelector<HTMLElement>(`[data-swimlane-cell="parent:${rootEpic.id}:triage"]`);
  expect(triageCell).toBeTruthy();
  await waitFor(() => expect(within(triageCell!).getByRole("link", { name: "四级叶子缺陷更新后标题" })).toBeTruthy());
});
