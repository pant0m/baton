import { describe, expect, test } from "vitest";
import { IssueSchema, type Issue } from "./schema";
import {
  buildParentSwimlanes,
  collectMissingParentIds,
  resolveTaskFamilyId,
  taskFamilyToneIndex,
} from "./swimlane-grouping";

function makeIssue(overrides: Partial<Record<string, unknown>> & { id: string; identifier: string; title: string }): Issue {
  return IssueSchema.parse({
    id: overrides.id,
    number: overrides.number ?? 1,
    identifier: overrides.identifier,
    title: overrides.title,
    description: "",
    status_key: overrides.status_key ?? "todo",
    priority: overrides.priority ?? "medium",
    assignee: overrides.assignee ?? null,
    creator: { type: "member", id: "user-1" },
    project_id: null,
    parent_id: overrides.parent_id ?? null,
    start_date: null,
    due_date: null,
    position: overrides.position ?? 1000,
    revision: 1,
    created_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-01T10:00:00Z",
    sub_issue_count: overrides.sub_issue_count ?? 0,
    sub_issue_done_count: overrides.sub_issue_done_count ?? 0,
    waiting_count: 0,
    has_cancelled_blocker: false,
    labels: [],
  });
}

describe("swimlane-grouping", () => {
  test("groups subtasks and parent across statuses into one horizontal parent swimlane", () => {
    const parent = makeIssue({
      id: "p-100",
      identifier: "BAT-100",
      title: "实现支付重构",
      status_key: "in_progress",
      sub_issue_count: 3,
      sub_issue_done_count: 1,
    });
    const childTodo = makeIssue({
      id: "c-101",
      identifier: "BAT-101",
      title: "迁移账单表",
      status_key: "todo",
      parent_id: "p-100",
    });
    const childReview = makeIssue({
      id: "c-102",
      identifier: "BAT-102",
      title: "接入回调验签",
      status_key: "review",
      parent_id: "p-100",
    });
    const childDone = makeIssue({
      id: "c-103",
      identifier: "BAT-103",
      title: "初始化配置",
      status_key: "done",
      parent_id: "p-100",
    });
    const solo = makeIssue({
      id: "s-200",
      identifier: "BAT-200",
      title: "修复登录文案错别字",
      status_key: "todo",
    });

    const lanes = buildParentSwimlanes({
      statusKeys: ["todo", "in_progress", "review", "done"],
      cardsByStatus: {
        todo: [childTodo, solo],
        in_progress: [parent],
        review: [childReview],
        done: [childDone],
      },
      knownById: new Map(),
    });

    expect(lanes).toHaveLength(2);
    const parentLane = lanes[0]!;
    expect(parentLane.kind).toBe("parent");
    expect(parentLane.familyId).toBe("p-100");
    expect(parentLane.parent?.identifier).toBe("BAT-100");
    expect(parentLane.totalCards).toBe(4);
    expect(parentLane.cardsByStatus.todo?.map(i => i.identifier)).toEqual(["BAT-101"]);
    expect(parentLane.cardsByStatus.in_progress?.map(i => i.identifier)).toEqual(["BAT-100"]);
    expect(parentLane.cardsByStatus.review?.map(i => i.identifier)).toEqual(["BAT-102"]);
    expect(parentLane.cardsByStatus.done?.map(i => i.identifier)).toEqual(["BAT-103"]);

    const standaloneLane = lanes[1]!;
    expect(standaloneLane.kind).toBe("standalone");
    expect(standaloneLane.totalCards).toBe(1);
    expect(standaloneLane.cardsByStatus.todo?.map(i => i.identifier)).toEqual(["BAT-200"]);
  });

  test("resolves multi-level ancestors and collects missing parent IDs when parent is filtered out", () => {
    const grandParent = makeIssue({
      id: "gp-1",
      identifier: "BAT-1",
      title: "史诗任务",
      sub_issue_count: 1,
    });
    const midParent = makeIssue({
      id: "mp-2",
      identifier: "BAT-2",
      title: "后端阶段",
      parent_id: "gp-1",
      sub_issue_count: 1,
    });
    const leaf = makeIssue({
      id: "leaf-3",
      identifier: "BAT-3",
      title: "编写 SQL",
      parent_id: "mp-2",
      status_key: "in_progress",
    });

    // Initially neither mp-2 nor gp-1 is in knownById.
    const emptyKnown = new Map<string, Issue>();
    expect(collectMissingParentIds([leaf], emptyKnown)).toEqual(["mp-2"]);

    // Once mp-2 is fetched, collectMissingParentIds discovers gp-1.
    const partialKnown = new Map<string, Issue>([["mp-2", midParent]]);
    expect(collectMissingParentIds([leaf], partialKnown)).toEqual(["gp-1"]);

    // Once gp-1 is also fetched, all three resolve to the same root family `gp-1`.
    const fullKnown = new Map<string, Issue>([
      ["mp-2", midParent],
      ["gp-1", grandParent],
    ]);
    expect(collectMissingParentIds([leaf], fullKnown)).toEqual([]);
    expect(resolveTaskFamilyId(leaf, fullKnown)).toBe("gp-1");
    expect(resolveTaskFamilyId(midParent, fullKnown)).toBe("gp-1");
    expect(resolveTaskFamilyId(grandParent, fullKnown)).toBe("gp-1");

    const lanes = buildParentSwimlanes({
      statusKeys: ["todo", "in_progress"],
      cardsByStatus: { todo: [], in_progress: [leaf] },
      knownById: fullKnown,
    });
    expect(lanes).toHaveLength(1);
    expect(lanes[0]?.familyId).toBe("gp-1");
    expect(lanes[0]?.parent?.identifier).toBe("BAT-1");
    expect(taskFamilyToneIndex("gp-1", 8)).toBeGreaterThanOrEqual(0);
    expect(taskFamilyToneIndex("gp-1", 8)).toBeLessThan(8);
  });
});
