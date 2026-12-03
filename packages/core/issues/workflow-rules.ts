import type { IssueType } from "../issue-types/schema";
import type { Project } from "../projects/schema";
import type { StatusCategory } from "../statuses/schema";
import type { Workflow, WorkflowStep, WorkflowStepInput } from "../workflows/schema";
import type { Issue } from "./schema";

type StepKey = Pick<WorkflowStepInput, "statusKey">;
type NextStep = Pick<WorkflowStepInput, "statusKey" | "nextStatusKey">;
type ProjectWorkflow = Pick<Project, "workflowId">;

export type StatusCategories = Readonly<Record<string, StatusCategory | undefined>>;
export type WorkflowSubject =
  | (ProjectWorkflow & { issueTypeKey?: string })
  | (Pick<Issue, "projectId"> & { issueTypeKey?: string; project?: ProjectWorkflow | null });
export type HandoffContext = {
  memberIds?: ReadonlySet<string>;
  setsAssignee?: boolean;
  changesProject?: boolean;
  hasScopedWorkflow?: boolean;
};

export interface ResolvedIssueWorkflow {
  workflowId: string | null;
  isScoped: boolean;
  steps: readonly WorkflowStep[] | null;
}

export function effectiveNext(steps: readonly NextStep[], statusKey: string, categories: StatusCategories): string | null {
  const index = steps.findIndex(step => step.statusKey === statusKey);
  const step = steps[index];
  if (!step) return null;
  if (step.nextStatusKey != null) return step.nextStatusKey;
  const current = categories[statusKey];
  if (current === "done" || current === "closed") return null;
  return steps.slice(index + 1).find(next => next.statusKey !== "blocked" && categories[next.statusKey] !== "closed")?.statusKey ?? null;
}

const fixedRanks = new Map([
  ["backlog", 0], ["todo", 1], ["blocked", 3], ["done", 4], ["cancelled", 5],
]);

export function normalizeSteps<T extends NextStep>(
  steps: readonly T[], categories: StatusCategories,
): (Omit<T, "position" | "effectiveNextStatusKey"> & { position: number; effectiveNextStatusKey: string | null })[] {
  const rank = (step: T) => fixedRanks.get(step.statusKey) ?? 2;
  const ordered = [...steps].sort((a, b) => rank(a) - rank(b));
  return ordered.map((step, position) => ({
    ...step, position, effectiveNextStatusKey: effectiveNext(ordered, step.statusKey, categories),
  }));
}

/**
 * Resolves the effective workflow ID, whether handoffs/reviews are scoped to it, and its ordered steps.
 * Pass `{ ...issue, project }` for an issue with a project.
 * An unloaded project or workflow list returns `steps: null`. A loaded list with no matching workflow returns `steps: []`.
 */
export function resolveIssueWorkflow(
  subject: WorkflowSubject,
  workflows: readonly (Pick<Workflow, "id" | "isDefault"> & { steps: readonly WorkflowStep[] })[] | null | undefined,
  issueTypes?: readonly Pick<IssueType, "key" | "workflowId">[] | null,
): ResolvedIssueWorkflow {
  const hasProjectScope = "projectId" in subject ? Boolean(subject.projectId) : true;
  if (!workflows) {
    return { workflowId: null, isScoped: hasProjectScope, steps: null };
  }
  if (issueTypes && subject.issueTypeKey) {
    const issueType = issueTypes.find(entry => entry.key === subject.issueTypeKey);
    if (issueType?.workflowId != null) {
      const matched = workflows.find(workflow => workflow.id === issueType.workflowId);
      if (matched) {
        return {
          workflowId: matched.id,
          isScoped: true,
          steps: [...matched.steps].sort((a, b) => a.position - b.position),
        };
      }
    }
  }
  const project = "projectId" in subject ? subject.project : subject;
  if ("projectId" in subject && subject.projectId === null) {
    const fallback = workflows.find(workflow => workflow.isDefault);
    return {
      workflowId: fallback?.id ?? null,
      isScoped: hasProjectScope,
      steps: fallback?.steps ?? [],
    };
  }
  if (!project) {
    return { workflowId: null, isScoped: hasProjectScope, steps: null };
  }
  const matched = workflows.find(workflow => workflow.id === project.workflowId);
  return {
    workflowId: matched?.id ?? null,
    isScoped: hasProjectScope,
    steps: matched?.steps ?? [],
  };
}

export function applicableSteps(
  subject: WorkflowSubject,
  workflows: readonly (Pick<Workflow, "id" | "isDefault"> & { steps: readonly WorkflowStep[] })[] | null | undefined,
  issueTypes?: readonly Pick<IssueType, "key" | "workflowId">[] | null,
): readonly WorkflowStep[] | null {
  return resolveIssueWorkflow(subject, workflows, issueTypes).steps;
}

export function canMoveTo(issue: Pick<Issue, "statusKey">, targetStatusKey: string, steps: readonly StepKey[] | null): boolean {
  return issue.statusKey === targetStatusKey || (steps?.some(step => step.statusKey === targetStatusKey) ?? false);
}

export function handoffTarget(
  issue: Pick<Issue, "projectId" | "statusKey">,
  targetStatusKey: string,
  steps: readonly Pick<WorkflowStep, "statusKey" | "handler">[] | null,
  context: HandoffContext,
): { type: "member"; id: string } | null {
  const hasScope = context.hasScopedWorkflow ?? Boolean(issue.projectId);
  if (issue.statusKey === targetStatusKey || !hasScope || context.setsAssignee || context.changesProject) return null;
  const handler = steps?.find(step => step.statusKey === targetStatusKey)?.handler;
  if (handler?.type !== "member" || handler.id === null) return null;
  if (context.memberIds && !context.memberIds.has(handler.id)) return null;
  return { type: "member", id: handler.id };
}

type AssignmentState = Pick<Issue, "statusKey" | "assignee"> & { projectId?: string | null };
type StartWorkflow = {
  isScoped: boolean;
  steps: readonly Pick<WorkflowStep, "statusKey" | "position" | "handler" | "requiresReview">[] | null;
};

export function issueStartOutcome({
  assignee, statusKey, statusCategory, waitingCount = 0, projectId, before, change = "assignment",
  workflow, assigneeAvailable = true, deferStart = false, startDeferred = false,
}: AssignmentState & {
  statusCategory?: StatusCategory;
  waitingCount?: number;
  before?: AssignmentState;
  change?: "assignment" | "status";
  workflow?: StartWorkflow;
  assigneeAvailable?: boolean;
  deferStart?: boolean;
  startDeferred?: boolean;
}): "none" | "backlog" | "closed" | "prerequisites" | "deferred" | "start" {
  if (!assigneeAvailable || (assignee?.type !== "agent" && assignee?.type !== "squad")) return "none";
  if (before && before.projectId !== projectId) return "none";
  if (change === "status" && before?.statusKey !== "backlog") return "none";
  if (change === "assignment" && before?.assignee?.type === assignee.type && before.assignee.id === assignee.id) return "none";
  if (statusKey === "backlog") return "backlog";
  if (statusCategory === "closed" || statusKey === "cancelled" ||
    before?.statusKey === "backlog" && (statusCategory === "done" || statusKey === "done")) return "closed";
  if (change === "assignment" && startDeferred) return "deferred";
  if (change === "status") {
    const targetStep = workflow?.steps?.find(step => step.statusKey === statusKey);
    if (!targetStep || targetStep.requiresReview) return "none";
    // Moving back to backlog invalidates approvals for later review gates.
    if (statusKey !== "blocked" && workflow?.steps?.some(step => step.requiresReview && step.position < targetStep.position)) return "none";
    const handler = targetStep.handler;
    if (workflow?.isScoped && handler.id && (handler.type !== assignee.type || handler.id !== assignee.id)) return "none";
    if (deferStart) return "deferred";
  }
  if (waitingCount > 0) return "prerequisites";
  return "start";
}
