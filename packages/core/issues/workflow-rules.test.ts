// @vitest-environment node
import { expect, test } from "vitest";
import { issueStartOutcome, applicableSteps, canMoveTo, effectiveNext, handoffTarget, normalizeSteps, resolveIssueWorkflow, slotNeighbours, type Workflow, type WorkflowStep } from "../index";

const categories = {
  custom_closed: "closed", custom_done: "done", done: "done", cancelled: "closed",
} as const;

const keys = ["backlog", "todo", "in_progress", "in_review", "custom_closed", "blocked", "custom_done", "done", "cancelled"];
const steps = keys.map(statusKey => ({ statusKey }));

// Same inputs and outcomes as TestDefaultNext in server/internal/service/workflow_rules_test.go.
test.each([
  ["backlog", "todo"],
  ["todo", "in_progress"],
  ["in_progress", "in_review"],
  ["in_review", "custom_done"],
  ["blocked", "custom_done"],
  ["done", null],
  ["cancelled", null],
  ["custom_closed", null],
  ["custom_done", null],
  ["missing", null],
])("effectiveNext resolves %s to %s", (key, next) => {
  expect(effectiveNext(steps, key, categories)).toBe(next);
});

test("explicit next targets take precedence, including on terminal steps", () => {
  expect(effectiveNext([{ statusKey: "done", nextStatusKey: "todo" }, { statusKey: "todo" }], "done", categories)).toBe("todo");
  expect(effectiveNext([{ statusKey: "todo" }], "todo", categories)).toBeNull();
});

test.each([
  {
    input: ["done", "review", "todo", "cancelled", "backlog", "blocked", "in_progress"],
    ordered: ["backlog", "todo", "review", "in_progress", "blocked", "done", "cancelled"],
    next: ["todo", "review", "in_progress", "done", "done", null, null],
  },
  {
    input: ["cancelled", "done", "review", "todo"],
    ordered: ["todo", "review", "done", "cancelled"],
    next: ["review", "done", null, null],
  },
])("normalizeSteps fixes custom workflow positions and recalculates the preview", ({ input, ordered, next }) => {
  const draft = input.map(statusKey => Object.freeze({ statusKey, position: 42, effectiveNextStatusKey: "old" }));
  const result = normalizeSteps(Object.freeze(draft), categories);
  expect(result.map(step => step.statusKey)).toEqual(ordered);
  expect(result.map(step => step.position)).toEqual(ordered.map((_, index) => index));
  expect(result.map(step => step.effectiveNextStatusKey)).toEqual(next);
  expect(draft.map(step => step.statusKey)).toEqual(input);
  expect(draft.every(step => step.position === 42 && step.effectiveNextStatusKey === "old")).toBe(true);
});

function step(statusKey: string, handler: WorkflowStep["handler"] = { type: "none", id: null }): WorkflowStep {
  return { statusKey, position: 0, handler, instructions: "", nextStatusKey: null, backStatusKey: null, effectiveNextStatusKey: null };
}
const custom = [step("todo"), step("review", { type: "member", id: "reviewer" }), step("done")];
const defaults = [step("done"), step("review"), step("backlog")];
const workflows = [
  { id: "delivery", isDefault: false, steps: custom },
  { id: "default", isDefault: true, steps: defaults },
] satisfies Pick<Workflow, "id" | "isDefault" | "steps">[];

test.each([
  ["project workflow", { workflowId: "delivery" }, custom],
  ["unprojected issue", { projectId: null }, defaults],
  ["unprojected issue with a stale project", { projectId: null, project: { workflowId: "delivery" } }, defaults],
  ["issue with loaded project", { projectId: "project", project: { workflowId: "delivery" } }, custom],
  ["issue with unloaded project", { projectId: "project" }, null],
  ["issue with unloaded project set to null", { projectId: "project", project: null }, null],
  ["missing custom workflow", { workflowId: "missing" }, []],
] as const)("applicableSteps uses the %s and preserves board order", (_name, subject, expected) => {
  expect(applicableSteps(subject, workflows)).toEqual(expected);
});

test("changing the workspace default leaves projects on their selected workflow", () => {
  const issue = { projectId: "project", project: { workflowId: "default" } };
  const nextWorkflows = workflows.map(workflow => ({ ...workflow, isDefault: workflow.id === "delivery" }));

  expect(applicableSteps(issue, workflows)).toEqual(defaults);
  expect(applicableSteps(issue, nextWorkflows)).toEqual(defaults);
  expect(applicableSteps({ projectId: null }, nextWorkflows)).toEqual(custom);
});

test("applicableSteps distinguishes an unloaded workflow list from a loaded empty workflow", () => {
  const subject = { projectId: null };
  expect(applicableSteps(subject, undefined)).toBeNull();
  expect(applicableSteps(subject, null)).toBeNull();
  expect(applicableSteps(subject, [])).toEqual([]);
  expect(applicableSteps(subject, [{ id: "default", isDefault: true, steps: [] }])).toEqual([]);
});

test("applicableSteps prioritizes an issue type's workflow over project and default workflows and sorts steps", () => {
  const triageSteps = [
    { ...step("done"), position: 2 },
    { ...step("todo"), position: 0 },
    { ...step("review"), position: 1 },
  ];
  const withTriage = [
    ...workflows,
    { id: "triage", isDefault: false, steps: triageSteps },
  ] satisfies Pick<Workflow, "id" | "isDefault" | "steps">[];
  const issueTypes = [
    { key: "bug", workflowId: "triage" },
    { key: "task", workflowId: null },
    { key: "stale", workflowId: "deleted-workflow" },
  ];

  // Type workflow overrides both project workflow and default workflow, sorted by step position
  expect(applicableSteps(
    { projectId: "project", issueTypeKey: "bug", project: { workflowId: "delivery" } },
    withTriage,
    issueTypes,
  )?.map((s) => s.statusKey)).toEqual(["todo", "review", "done"]);

  // Falls back to project workflow when type has workflowId: null
  expect(applicableSteps(
    { projectId: "project", issueTypeKey: "task", project: { workflowId: "delivery" } },
    withTriage,
    issueTypes,
  )).toEqual(custom);

  // Falls back to default/project workflow when type's workflowId is missing from workflows
  expect(applicableSteps(
    { projectId: null, issueTypeKey: "stale" },
    withTriage,
    issueTypes,
  )).toEqual(defaults);
});

test("unloaded steps allow staying but offer no status change or handoff", () => {
  const issue = { statusKey: "todo", projectId: "project" };
  expect(canMoveTo(issue, "todo", null)).toBe(true);
  expect(canMoveTo(issue, "review", null)).toBe(false);
  expect(handoffTarget(issue, "review", null, {})).toBeNull();
});

test.each([
  ["legacy", true],
  ["review", true],
  ["done", true],
  ["blocked", false],
])("canMoveTo allows a stay or an applicable step: %s", (statusKey, allowed) => {
  expect(canMoveTo({ statusKey: "legacy" }, statusKey, custom)).toBe(allowed);
});

test("handoffTarget previews only eligible member handoffs", () => {
  const issue = { statusKey: "todo", projectId: "project" };
  const memberIds = new Set(["reviewer"]);
  expect(handoffTarget(issue, "review", custom, { memberIds })).toEqual({ type: "member", id: "reviewer" });
  expect(handoffTarget(issue, "review", custom, {})).toEqual({ type: "member", id: "reviewer" });
  expect(handoffTarget(issue, "review", custom, { memberIds: new Set() })).toBeNull();
  expect(handoffTarget(issue, "review", custom, { setsAssignee: true })).toBeNull();
  expect(handoffTarget(issue, "review", custom, { changesProject: true })).toBeNull();
  expect(handoffTarget({ ...issue, statusKey: "review" }, "review", custom, { memberIds })).toBeNull();
  expect(handoffTarget({ ...issue, projectId: null }, "review", custom, { memberIds })).toBeNull();
  expect(handoffTarget({ ...issue, projectId: null }, "review", custom, { memberIds, hasScopedWorkflow: true }))
    .toEqual({ type: "member", id: "reviewer" });
  expect(handoffTarget({ ...issue, projectId: null }, "review", custom, { memberIds, hasScopedWorkflow: false }))
    .toBeNull();
  expect(handoffTarget(issue, "done", custom, { memberIds })).toBeNull();
  expect(handoffTarget(issue, "missing", custom, { memberIds })).toBeNull();
  expect(handoffTarget(issue, "review", [step("review", { type: "agent", id: "reviewer" })], { memberIds })).toBeNull();
});

test("resolveIssueWorkflow returns workflowId, isScoped, and sorted steps across type, project, and default scopes", () => {
  const triageSteps = [
    { ...step("done"), position: 1 },
    { ...step("todo"), position: 0 },
  ];
  const allWorkflows = [
    ...workflows,
    { id: "triage", isDefault: false, steps: triageSteps },
  ] satisfies Pick<Workflow, "id" | "isDefault" | "steps">[];
  const issueTypes = [
    { key: "bug", workflowId: "triage" },
    { key: "task", workflowId: null },
  ];

  expect(resolveIssueWorkflow({ projectId: null, issueTypeKey: "bug" }, null, issueTypes)).toEqual({
    workflowId: null,
    isScoped: false,
    steps: null,
  });
  expect(resolveIssueWorkflow({ projectId: "proj-1", issueTypeKey: "task" }, null, issueTypes)).toEqual({
    workflowId: null,
    isScoped: true,
    steps: null,
  });
  expect(resolveIssueWorkflow({ projectId: null, issueTypeKey: "bug" }, allWorkflows, issueTypes)).toEqual({
    workflowId: "triage",
    isScoped: true,
    steps: [triageSteps[1], triageSteps[0]],
  });
  expect(resolveIssueWorkflow({ projectId: null, issueTypeKey: "task" }, allWorkflows, issueTypes)).toEqual({
    workflowId: "default",
    isScoped: false,
    steps: defaults,
  });
  expect(resolveIssueWorkflow(
    { projectId: "proj-1", issueTypeKey: "task", project: { workflowId: "delivery" } },
    allWorkflows,
    issueTypes,
  )).toEqual({
    workflowId: "delivery",
    isScoped: true,
    steps: custom,
  });
});

test.each([
  [["a", "b"], 0, "other", null, "a"],
  [["a", "b"], 1, "other", "a", "b"],
  [["a", "b"], 2, "other", "b", null],
  [["moved", "a", "b"], 1, "moved", "a", "b"],
  [["a", "moved", "b"], 1, "moved", "a", "b"],
  [["a", "b", "moved"], 0, "moved", null, "a"],
  [["moved"], 0, "moved", null, null],
  [["a"], 9, "other", "a", null],
  [["a"], -1, "other", null, "a"],
] as const)("slotNeighbours for %j at %s excluding %s", (column, index, moved, beforeId, afterId) => {
  expect(slotNeighbours(column.map(id => ({ id })), index, moved)).toEqual({ beforeId, afterId });
});

test.each([
  ["filtered column", ["a", "hidden", "b"], ["a", "b"], 1, { beforeId: "a", afterId: "b" }],
  ["partly loaded column", ["a", "b", "unloaded"], ["a", "b"], 2, { beforeId: "b", afterId: null }],
] as const)("slotNeighbours uses visible anchors on a %s", (_name, real, visible, index, expected) => {
  const column = real.filter(id => visible.some(visibleId => visibleId === id)).map(id => ({ id }));
  expect(slotNeighbours(column, index, "moving")).toEqual(expected);
});

test("explicit assignment predicts the issue run trigger", () => {
  const agent = { type: "agent", id: "agent-1" } as const;
  const squad = { type: "squad", id: "squad-1" } as const;
  const base = { statusKey: "todo", assignee: agent };
  expect(issueStartOutcome(base)).toBe("start");
  expect(issueStartOutcome({ ...base, assignee: squad })).toBe("start");
  expect(issueStartOutcome({ ...base, assignee: { type: "member", id: "member-1" } })).toBe("none");
  expect(issueStartOutcome({ ...base, statusKey: "backlog" })).toBe("backlog");
  expect(issueStartOutcome({ ...base, statusCategory: "closed" })).toBe("closed");
  expect(issueStartOutcome({ ...base, waitingCount: 1 })).toBe("prerequisites");
  expect(issueStartOutcome({ ...base, startDeferred: true })).toBe("deferred");
  expect(issueStartOutcome({ ...base, before: { ...base, projectId: null }, projectId: "other" })).toBe("none");
  expect(issueStartOutcome({ ...base, before: base })).toBe("none");
});

test("moving out of backlog starts only the assignee the server would enqueue", () => {
  const agent = { type: "agent", id: "agent-1" } as const;
  const squad = { type: "squad", id: "squad-1" } as const;
  const todo = { statusKey: "todo", position: 1, handler: { type: "none", id: null } } as const;
  const before = { statusKey: "backlog", assignee: agent };
  const move = {
    assignee: agent, before, statusKey: todo.statusKey, change: "status" as const,
    workflow: { isScoped: true, steps: [todo] },
  };

  expect(issueStartOutcome(move)).toBe("start");
  expect(issueStartOutcome({ ...move, assignee: squad, before: { ...before, assignee: squad } })).toBe("start");
  expect(issueStartOutcome({ ...move, assignee: null })).toBe("none");
  expect(issueStartOutcome({ ...move, assignee: { type: "member", id: "member-1" } })).toBe("none");
  expect(issueStartOutcome({ ...move, statusKey: "backlog" })).toBe("backlog");
  expect(issueStartOutcome({ ...move, before: { ...before, statusKey: "todo" } })).toBe("none");
  expect(issueStartOutcome({ ...move, statusKey: "cancelled", statusCategory: "closed",
    workflow: { ...move.workflow, steps: [{ ...todo, statusKey: "cancelled" }] } })).toBe("closed");
  expect(issueStartOutcome({ ...move, statusKey: "verified", statusCategory: "done",
    workflow: { ...move.workflow, steps: [{ ...todo, statusKey: "verified" }] } })).toBe("closed");
  expect(issueStartOutcome({ ...move, waitingCount: 1 })).toBe("prerequisites");
  const deferred = { ...move, deferStart: true };
  expect(issueStartOutcome(deferred)).toBe("deferred");
  expect(issueStartOutcome({ ...deferred, waitingCount: 1 })).toBe("deferred");
  expect(issueStartOutcome({ ...deferred, assignee: squad, before: { ...before, assignee: squad } })).toBe("deferred");
  expect(issueStartOutcome({ ...deferred, before: { ...before, statusKey: "todo" } })).toBe("none");
  expect(issueStartOutcome({ ...deferred, statusCategory: "closed" })).toBe("closed");
  expect(issueStartOutcome({ ...move, assigneeAvailable: false })).toBe("none");
  expect(issueStartOutcome({ ...move, workflow: undefined })).toBe("none");
  const memberHandoff = { ...todo, handler: { type: "member", id: "member-1" } } as const;
  expect(issueStartOutcome({ ...move, workflow: { ...move.workflow, steps: [memberHandoff] } })).toBe("none");
  expect(issueStartOutcome({ ...move, workflow: { ...move.workflow, steps: [{ ...todo, handler: squad }] } })).toBe("none");
  expect(issueStartOutcome({ ...move, workflow: { ...move.workflow, steps: [{ ...todo, handler: agent }] } })).toBe("start");
  expect(issueStartOutcome({ ...move, workflow: { isScoped: false, steps: [memberHandoff] } })).toBe("start");
  expect(issueStartOutcome({ ...move, workflow: { ...move.workflow, steps: [{ ...memberHandoff, requiresReview: true }] } })).toBe("none");

  const review = { ...memberHandoff, statusKey: "review", position: 2, requiresReview: true };
  const afterReview = { ...todo, statusKey: "after_review", position: 3 };
  const blocked = { ...afterReview, statusKey: "blocked" };
  const workflow = { isScoped: true, steps: [review, afterReview, blocked] };
  expect(issueStartOutcome({ ...move, statusKey: afterReview.statusKey, workflow })).toBe("none");
  expect(issueStartOutcome({ ...move, statusKey: blocked.statusKey, workflow })).toBe("start");
});
