import { expect, test } from "vitest";
import { createMemoryStorage } from "../platform/storage";
import { SavedIssueViewSchema, sameIssueViewSnapshot, savedIssueViewBody } from "../issue-views/schema";
import { matchesIssue } from "./cache";
import { IssueSchema, issueListParams, normalizeIssueFilters } from "./schema";
import { createIssueViewStore, DEFAULT_CARD_PROPERTIES } from "./view-store";

test("issueListParams serializes multi-dimensional filters, include_subtasks=false, and filter_rules", () => {
  const params = issueListParams({
    assigneeType: "agent",
    agentStatus: "running",
    readState: "unread",
    subscribed: true,
    relation: "blocked",
    projectStatus: "in_progress",
    due: "overdue",
    includeSubtasks: false,
    priorities: ["urgent", "high"],
    labelIds: ["lbl-2", "lbl-1"],
    filterRules: {
      op: "or",
      conditions: [{ field: "priority", op: "is", value: "urgent" }],
    },
    sort: "updated",
    order: "desc",
  });
  expect(params.get("assignee_type")).toBe("agent");
  expect(params.get("agent_status")).toBe("running");
  expect(params.get("read_state")).toBe("unread");
  expect(params.get("subscribed")).toBe("true");
  expect(params.get("relation")).toBe("blocked");
  expect(params.get("project_status")).toBe("in_progress");
  expect(params.get("due")).toBe("overdue");
  expect(params.get("include_subtasks")).toBe("false");
  expect(params.getAll("priority")).toEqual(["high", "urgent"]);
  expect(params.getAll("label_id")).toEqual(["lbl-1", "lbl-2"]);
  expect(JSON.parse(params.get("filter_rules") ?? "{}")).toEqual({
    op: "or",
    conditions: [{ field: "priority", op: "is", value: "urgent" }],
  });
  expect(params.get("sort")).toBe("updated");
  expect(params.get("order")).toBe("desc");
});

test("IssueSchema parses active run and PR card metadata and omits them when absent", () => {
  const base = {
    id: "i-1", number: 1, identifier: "ACM-1", title: "Test", description: "",
    status_key: "todo", priority: "high", assignee: null,
    creator: { type: "member", id: "u-1" }, project_id: null, parent_id: null,
    start_date: null, due_date: null, position: 0, revision: 1,
    created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
    sub_issue_count: 0, sub_issue_done_count: 0,
  };
  const plain = IssueSchema.parse(base);
  expect(plain.activeRunStatus).toBeUndefined();
  expect(plain.prCount).toBeUndefined();

  const enriched = IssueSchema.parse({
    ...base,
    active_run_status: "running",
    active_agent_name: "Builder",
    pr_count: 2,
    pr_state: "open",
  });
  expect(enriched.activeRunStatus).toBe("running");
  expect(enriched.activeAgentName).toBe("Builder");
  expect(enriched.prCount).toBe(2);
  expect(enriched.prState).toBe("open");
});

test("issue view store persists table layout and display options", () => {
  const storage = createMemoryStorage();
  const first = createIssueViewStore(storage, "ws-1", "u-1");
  expect(first.getState().cardProperties).toEqual(DEFAULT_CARD_PROPERTIES);
  first.getState().setView("table");
  first.getState().setGroupBy("priority");
  first.getState().setSwimlaneBy("assignee");
  first.getState().setSort("updated", "asc");
  first.getState().setIncludeSubtasks(false);
  first.getState().toggleCardProperty("dueDate");

  const reloaded = createIssueViewStore(storage, "ws-1", "u-1");
  expect(reloaded.getState().view).toBe("table");
  expect(reloaded.getState().groupBy).toBe("priority");
  expect(reloaded.getState().swimlaneBy).toBe("assignee");
  expect(reloaded.getState().sortBy).toBe("updated");
  expect(reloaded.getState().sortDir).toBe("asc");
  expect(reloaded.getState().includeSubtasks).toBe(false);
  expect(reloaded.getState().cardProperties).toContain("dueDate");
});

test("SavedIssueViewSchema round-trips table layout, display options, pinned, and issueCount", () => {
  const now = "2026-01-01T00:00:00Z";
  const parsed = SavedIssueViewSchema.parse({
    id: "v-1", name: "Running Table", project_id: null, layout: "table",
    shared: true, owner: { id: "u-1", name: "Alice" }, mine: true, issue_count: 7,
    created_at: now, updated_at: now,
    filters: {
      agent_status: "running",
      group_by: "assignee",
      sort_by: "updated",
      sort_dir: "desc",
      include_subtasks: false,
      card_properties: ["priority", "dueDate"],
      pinned: true,
      status_keys: [],
      hidden_columns: [],
    },
  });
  expect(parsed.layout).toBe("table");
  expect(parsed.issueCount).toBe(7);
  expect(parsed.pinned).toBe(true);
  expect(parsed.groupBy).toBe("assignee");
  expect(parsed.sortBy).toBe("updated");
  expect(parsed.includeSubtasks).toBe(false);
  expect(parsed.filters.agentStatus).toBe("running");

  const body = savedIssueViewBody({
    name: "Running Table",
    shared: true,
    snapshot: {
      layout: "table",
      hiddenColumns: [],
      filters: { agentStatus: "running", statusKey: [] },
      groupBy: "assignee",
      sortBy: "updated",
      sortDir: "desc",
      includeSubtasks: false,
      cardProperties: ["priority", "dueDate"],
      pinned: true,
    },
  });
  expect(body.layout).toBe("table");
  expect(body.filters?.pinned).toBe(true);
  expect(body.filters?.group_by).toBe("assignee");
  expect(body.filters?.include_subtasks).toBe(false);
});

test("self_completed issue field and filter facet round-trip across schemas, params, views, and cache", () => {
  const base = {
    id: "i-self", number: 2, identifier: "ACM-2", title: "Agent task", description: "",
    status_key: "done", priority: "medium", assignee: null,
    creator: { type: "agent", id: "a-1" }, project_id: null, parent_id: null,
    start_date: null, due_date: null, position: 0, revision: 1,
    created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
    sub_issue_count: 0, sub_issue_done_count: 0,
  };
  const normal = IssueSchema.parse(base);
  expect(normal.selfCompleted).toBe(false);
  expect(IssueSchema.parse({ ...base, self_completed: "malformed" }).selfCompleted).toBe(false);
  const selfDone = IssueSchema.parse({ ...base, self_completed: true });
  expect(selfDone.selfCompleted).toBe(true);

  const params = issueListParams({
    selfCompleted: true,
    filterRules: { op: "and", conditions: [{ field: "self_completed", op: "is", value: "true" }] },
  });
  expect(params.get("self_completed")).toBe("true");
  expect(JSON.parse(params.get("filter_rules") ?? "{}")).toEqual({
    op: "and",
    conditions: [{ field: "self_completed", op: "is", value: "true" }],
  });

  expect(matchesIssue(selfDone, normalizeIssueFilters({ selfCompleted: true }))).toBe(true);
  expect(matchesIssue(normal, normalizeIssueFilters({ selfCompleted: true }))).toBe(false);
  expect(matchesIssue(normal, normalizeIssueFilters({ selfCompleted: false }))).toBe(true);

  const now = "2026-01-01T00:00:00Z";
  const view = SavedIssueViewSchema.parse({
    id: "v-self", name: "Self Completed", project_id: null, layout: "list",
    shared: false, owner: { id: "u-1", name: "Alice" }, mine: true,
    created_at: now, updated_at: now,
    filters: { self_completed: true, status_keys: [], hidden_columns: [] },
  });
  expect(view.filters.selfCompleted).toBe(true);
  const body = savedIssueViewBody({
    name: "Self Completed",
    snapshot: { layout: "list", hiddenColumns: [], filters: { selfCompleted: true, statusKey: [] } },
  });
  expect(body.filters?.self_completed).toBe(true);
  expect(sameIssueViewSnapshot(
    { layout: "list", hiddenColumns: [], filters: { selfCompleted: true, statusKey: [] } },
    { layout: "list", hiddenColumns: [], filters: { selfCompleted: false, statusKey: [] } },
  )).toBe(false);
});
