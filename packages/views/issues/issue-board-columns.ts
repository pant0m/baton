import type { CreateIssueInput, IssueType, Status, Workflow, WorkflowStep } from "@baton/core";

export type BuiltInPreset = "running" | "subscribed" | "unassigned_project";

export type CreateDialogPreset = {
  initialStatusKey?: string;
  initialPriority?: CreateIssueInput["priority"];
  initialProjectId?: string;
  initialParent?: string;
  initialAssignee?: NonNullable<CreateIssueInput["assignee"]>;
  initialTitle?: string;
  initialDescription?: string;
};

export function parsePreset(search: string): BuiltInPreset | null {
  const value = new URLSearchParams(search).get("preset");
  if (value === "running" || value === "subscribed" || value === "unassigned_project") return value;
  return null;
}

export function computeWorkflowKeys({
  steps,
  filterTypeKey,
  workflows,
  issueTypes,
  statuses,
}: {
  steps: readonly WorkflowStep[] | null;
  filterTypeKey?: string;
  workflows?: readonly Workflow[];
  issueTypes?: readonly IssueType[];
  statuses: readonly Status[];
}): string[] {
  if (!steps) return [];
  const baseKeys = steps.map(step => step.statusKey);
  if (filterTypeKey || !workflows || !issueTypes) return baseKeys;
  const baseSet = new Set(baseKeys);
  const extraList: string[] = [];
  const extraSeen = new Set<string>();
  for (const issueType of issueTypes) {
    if (issueType.workflowId === null) continue;
    const bound = workflows.find(workflow => workflow.id === issueType.workflowId);
    if (!bound) continue;
    const sortedSteps = [...bound.steps].sort((a, b) => a.position - b.position);
    for (const step of sortedSteps) {
      if (!baseSet.has(step.statusKey) && !extraSeen.has(step.statusKey)) {
        extraSeen.add(step.statusKey);
        extraList.push(step.statusKey);
      }
    }
  }
  if (extraList.length === 0) return baseKeys;
  const statusOrder = new Map(statuses.map((status, idx) => [status.key, idx]));
  extraList.sort((left, right) => {
    const leftIdx = statusOrder.get(left);
    const rightIdx = statusOrder.get(right);
    if (leftIdx !== undefined && rightIdx !== undefined) return leftIdx - rightIdx;
    return 0;
  });
  const headExtras = extraList.filter(key => key === "backlog");
  const middleExtras = extraList.filter(key => key !== "backlog");
  const tailIndex = baseKeys.findIndex(key => {
    if (key === "blocked" || key === "done" || key === "cancelled") return true;
    const category = statuses.find(status => status.key === key)?.category;
    return category === "done" || category === "closed";
  });
  if (tailIndex < 0) return [...headExtras, ...baseKeys, ...middleExtras];
  return [...headExtras, ...baseKeys.slice(0, tailIndex), ...middleExtras, ...baseKeys.slice(tailIndex)];
}
