import type { WorkflowStepInput } from "./schema";

export const requiredWorkflowStatusKeys = ["todo", "done", "cancelled"] as const;

export function fixedWorkflowStep(statusKey: string): "head" | "tail" | undefined {
  if (statusKey === "backlog" || statusKey === "todo") return "head";
  if (statusKey === "blocked" || statusKey === "done" || statusKey === "cancelled") return "tail";
}

export function canSetWorkflowHandoff(statusKey: string) {
  return !["backlog", "done", "cancelled"].includes(statusKey);
}

export type WorkflowDraftError = {
  field: "name" | "description" | "steps" | "next_status_key" | "back_status_key" | "instructions";
  reason: "name" | "reserved_name" | "name_control" | "description" | "required" | "limit" | "target" | "instructions";
  statusKey?: string;
};

export function validateWorkflowDraft(
  name: string, description: string, steps: readonly WorkflowStepInput[], isDefault = false,
): WorkflowDraftError[] {
  const errors: WorkflowDraftError[] = [];
  const trimmedName = name.trim();
  const length = [...trimmedName].length;
  if (!isDefault) {
    if (/\p{Cc}/u.test(name)) errors.push({ field: "name", reason: "name_control" });
    else if (trimmedName.toLowerCase() === "default") errors.push({ field: "name", reason: "reserved_name" });
    else if (length < 1 || length > 64) errors.push({ field: "name", reason: "name" });
  }
  if ([...description].length > 256 || description.includes("\0")) errors.push({ field: "description", reason: "description" });
  if (isDefault) return errors;
  const keys = new Set(steps.map(step => step.statusKey));
  if (requiredWorkflowStatusKeys.some(key => !keys.has(key))) errors.push({ field: "steps", reason: "required" });
  if (steps.length > 50) errors.push({ field: "steps", reason: "limit" });
  for (const { statusKey, nextStatusKey, backStatusKey, instructions } of steps) {
    const invalidTarget = (key: string | null | undefined) => key != null && (key === statusKey || !keys.has(key));
    if (invalidTarget(nextStatusKey)) errors.push({ field: "next_status_key", reason: "target", statusKey });
    if (invalidTarget(backStatusKey)) errors.push({ field: "back_status_key", reason: "target", statusKey });
    if (instructions && ([...instructions].length > 8000 || instructions.includes("\0"))) {
      errors.push({ field: "instructions", reason: "instructions", statusKey });
    }
  }
  return errors;
}
