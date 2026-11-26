import type { Project } from "../projects/schema";
import type { StatusCategory } from "../statuses/schema";
import type { Workflow, WorkflowStep, WorkflowStepInput } from "../workflows/schema";
import type { Issue } from "./schema";

type StepKey = Pick<WorkflowStepInput, "statusKey">;
type NextStep = Pick<WorkflowStepInput, "statusKey" | "nextStatusKey">;
type ProjectWorkflow = Pick<Project, "workflowId" | "usesDefault">;

export type StatusCategories = Readonly<Record<string, StatusCategory | undefined>>;
export type WorkflowSubject = ProjectWorkflow | (Pick<Issue, "projectId"> & { project?: ProjectWorkflow | null });
export type HandoffContext = {
  memberIds?: ReadonlySet<string>;
  setsAssignee?: boolean;
  changesProject?: boolean;
};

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
 * Pass { ...issue, project } for an issue with a project.
 * An unloaded project or workflow list returns null. A loaded list with no matching workflow returns [].
 */
export function applicableSteps(
  subject: WorkflowSubject,
  workflows: readonly (Pick<Workflow, "id" | "isDefault"> & { steps: readonly WorkflowStep[] })[] | null | undefined,
): readonly WorkflowStep[] | null {
  if (!workflows) return null;
  const project = "projectId" in subject ? subject.project : subject;
  if (("projectId" in subject && subject.projectId === null) || project?.usesDefault) {
    return workflows.find(workflow => workflow.isDefault)?.steps ?? [];
  }
  return project ? workflows.find(workflow => workflow.id === project.workflowId)?.steps ?? [] : null;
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
  if (issue.statusKey === targetStatusKey || !issue.projectId || context.setsAssignee || context.changesProject) return null;
  const handler = steps?.find(step => step.statusKey === targetStatusKey)?.handler;
  if (handler?.type !== "member" || handler.id === null) return null;
  if (context.memberIds && !context.memberIds.has(handler.id)) return null;
  return { type: "member", id: handler.id };
}
