import { describe, expect, test } from "vitest";
import { ActivitySchema } from "../activities/schema";
import { RunSchema } from "../runs/schema";
import { StatusSchema } from "../statuses/schema";
import { WorkflowStepSchema } from "../workflows/schema";
import { buildIssueHandoffSwimlane } from "./handoff-swimlane";
import { IssueSchema } from "./schema";

const ISSUE_UUID = "11111111-1111-4111-8111-111111111111";

const statuses = [
  { key: "todo", name: "待办", category: "unstarted", color: "#94a3b8", position: 0, is_builtin: true },
  { key: "in_progress", name: "进行中", category: "started", color: "#3b82f6", position: 1, is_builtin: true },
  { key: "in_review", name: "待审核", category: "started", color: "#f59e0b", position: 2, is_builtin: false },
  { key: "done", name: "已完成", category: "done", color: "#10b981", position: 3, is_builtin: true },
].map(row => StatusSchema.parse(row));

const workflowSteps = [
  {
    status_key: "todo",
    position: 0,
    handler: { type: "none", id: null },
    instructions: "",
    next_status_key: "in_progress",
    back_status_key: null,
    effective_next_status_key: "in_progress",
  },
  {
    status_key: "in_progress",
    position: 1,
    handler: { type: "agent", id: "agent-dev" },
    instructions: "Implement feature",
    next_status_key: "in_review",
    back_status_key: "todo",
    effective_next_status_key: "in_review",
  },
  {
    status_key: "in_review",
    requires_review: true,
    position: 2,
    handler: { type: "member", id: "member-reviewer" },
    instructions: "Review diff",
    next_status_key: "done",
    back_status_key: "in_progress",
    effective_next_status_key: "done",
  },
  {
    status_key: "done",
    position: 3,
    handler: { type: "none", id: null },
    instructions: "",
    next_status_key: null,
    back_status_key: null,
    effective_next_status_key: null,
  },
].map(step => WorkflowStepSchema.parse(step));

describe("buildIssueHandoffSwimlane", () => {
  test("reconstructs multi-role forward, return rework, and planned handoffs on a single issue", () => {
    const issue = IssueSchema.parse({
      id: ISSUE_UUID,
      number: 42,
      identifier: "BAT-42",
      title: "支付鉴权改造",
      description: "",
      status_key: "in_review",
      priority: "high",
      assignee: { type: "member", id: "member-reviewer" },
      creator: { type: "member", id: "member-pm" },
      project_id: "proj-1",
      parent_id: null,
      start_date: null,
      due_date: null,
      position: 1000,
      revision: 5,
      created_at: "2026-12-01T08:00:00Z",
      updated_at: "2026-12-01T09:30:00Z",
      sub_issue_count: 0,
      sub_issue_done_count: 0,
      waiting_count: 0,
      has_cancelled_blocker: false,
      labels: [],
    });

    const activities = [
      {
        id: "00000000-0000-4000-8000-000000000001",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-pm" },
        action: "created",
        details: {},
        created_at: "2026-12-01T08:00:00Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000002",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-pm" },
        action: "status_changed",
        details: {
          from: "todo",
          to: "in_progress",
          handoff: { type: "agent", id: "agent-dev", from: null },
        },
        created_at: "2026-12-01T08:05:00Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000003",
        issue_id: ISSUE_UUID,
        actor: { type: "agent", id: "agent-dev" },
        action: "status_changed",
        details: {
          from: "in_progress",
          to: "in_review",
          handoff: { type: "member", id: "member-reviewer", from: { type: "agent", id: "agent-dev" } },
        },
        created_at: "2026-12-01T08:25:00Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000004",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-reviewer" },
        action: "review_returned",
        details: {
          review_id: "rev-1",
          round_no: 1,
          reviewer_id: "member-reviewer",
          reason: "补充幂等校验",
        },
        created_at: "2026-12-01T08:40:00Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000005",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-reviewer" },
        action: "status_changed",
        details: {
          from: "in_review",
          to: "in_progress",
          handoff: { type: "agent", id: "agent-dev", from: { type: "member", id: "member-reviewer" } },
        },
        created_at: "2026-12-01T08:40:00Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000006",
        issue_id: ISSUE_UUID,
        actor: { type: "agent", id: "agent-dev" },
        action: "status_changed",
        details: {
          from: "in_progress",
          to: "in_review",
          handoff: { type: "member", id: "member-reviewer", from: { type: "agent", id: "agent-dev" } },
        },
        created_at: "2026-12-01T09:15:00Z",
      },
    ].map(raw => ActivitySchema.parse(raw));

    const run1 = RunSchema.parse({
      id: "run-1",
      workspace_id: "ws-1",
      scope: "issue",
      issue_id: ISSUE_UUID,
      chat_id: null,
      squad_id: null,
      agent_id: "agent-dev",
      runtime_id: "rt-1",
      trigger_kind: "workflow",
      triggered_by_type: "member",
      triggered_by_id: "member-pm",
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
      claimed_at: "2026-12-01T08:05:02Z",
      started_at: "2026-12-01T08:05:03Z",
      finished_at: "2026-12-01T08:24:59Z",
      last_heartbeat_at: "2026-12-01T08:24:59Z",
      created_at: "2026-12-01T08:05:01Z",
      updated_at: "2026-12-01T08:24:59Z",
    });

    const graph = buildIssueHandoffSwimlane({
      issue,
      statuses,
      workflowSteps,
      activities,
      runs: [run1],
    });

    expect(graph.columns.map(c => c.statusKey)).toEqual(["todo", "in_progress", "in_review", "done"]);
    expect(graph.visits.map(v => `${v.stepNumber}:${v.statusKey}:${v.laneKey}`)).toEqual([
      "1:todo:member:member-pm",
      "2:in_progress:agent:agent-dev",
      "3:in_review:member:member-reviewer",
      "4:in_progress:agent:agent-dev",
      "5:in_review:member:member-reviewer",
    ]);
    expect(graph.visits[1]?.runs.map(r => r.id)).toEqual(["run-1"]);
    expect(graph.visits[2]?.reviews.map(r => r.action)).toEqual(["review_returned"]);
    expect(graph.stats.returnCount).toBe(1);
    expect(graph.edges.map(e => e.kind)).toEqual(["forward", "forward", "return", "forward", "planned"]);
    expect(graph.plannedNodes.map(p => p.statusKey)).toEqual(["done"]);
    expect(graph.lanes.map(l => l.key)).toEqual([
      "member:member-pm",
      "agent:agent-dev",
      "member:member-reviewer",
    ]);
  });

  test("attaches review_returned to the exact review visit even when multiple rounds happen within 50ms", () => {
    const issue = IssueSchema.parse({
      id: ISSUE_UUID,
      number: 43,
      identifier: "BAT-43",
      title: "毫秒级连续流转回归测试",
      description: "",
      status_key: "in_review",
      priority: "high",
      assignee: { type: "member", id: "member-reviewer" },
      creator: { type: "member", id: "member-pm" },
      project_id: "proj-1",
      parent_id: null,
      start_date: null,
      due_date: null,
      position: 1000,
      revision: 5,
      created_at: "2026-12-01T08:00:00.010Z",
      updated_at: "2026-12-01T08:00:00.050Z",
      sub_issue_count: 0,
      sub_issue_done_count: 0,
      waiting_count: 0,
      has_cancelled_blocker: false,
      labels: [],
    });

    const activities = [
      {
        id: "00000000-0000-4000-8000-000000000021",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-pm" },
        action: "created",
        details: {},
        created_at: "2026-12-01T08:00:00.010Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000022",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-pm" },
        action: "status_changed",
        details: { from: "todo", to: "in_progress" },
        created_at: "2026-12-01T08:00:00.020Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000023",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-pm" },
        action: "status_changed",
        details: { from: "in_progress", to: "in_review" },
        created_at: "2026-12-01T08:00:00.030Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000024",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-reviewer" },
        action: "status_changed",
        details: { from: "in_review", to: "in_progress" },
        created_at: "2026-12-01T08:00:00.040Z",
      },
      {
        // Even if `review_returned` has a higher UUID than `status_changed` in the same transaction timestamp `.040Z`:
        id: "00000000-0000-4000-8000-000000000025",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-reviewer" },
        action: "review_returned",
        details: { review_id: "r1", round_no: 1, reviewer_id: "member-reviewer", reason: "补充重放校验" },
        created_at: "2026-12-01T08:00:00.040Z",
      },
      {
        id: "00000000-0000-4000-8000-000000000026",
        issue_id: ISSUE_UUID,
        actor: { type: "member", id: "member-pm" },
        action: "status_changed",
        details: { from: "in_progress", to: "in_review" },
        created_at: "2026-12-01T08:00:00.050Z",
      },
    ].map(raw => ActivitySchema.parse(raw));

    const graph = buildIssueHandoffSwimlane({ issue, statuses, workflowSteps, activities });
    expect(graph.visits).toHaveLength(5);
    expect(graph.visits[2]?.reviews.map(r => r.reason)).toEqual(["补充重放校验"]);
    expect(graph.visits[4]?.reviews).toHaveLength(0);
    expect(graph.stats.returnCount).toBe(1);
  });
});
