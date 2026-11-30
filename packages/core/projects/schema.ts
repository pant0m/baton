import { z } from "zod";
import { actorSchema, date, prioritySchema, statusUsageSchema, timestamp, withUnknown, type ActorInput, type Priority } from "../api/work-fields";
import type { StatusRemap } from "../workflows/schema";

const projectFields = z.object({
  id: z.string(),
  name: z.string(),
  icon: z.string(),
  status: withUnknown(["planned", "in_progress", "paused", "completed", "cancelled"]),
  priority: prioritySchema,
  lead: actorSchema.nullable(),
  start_date: date,
  target_date: date,
  workflow_id: z.string(),
  uses_default: z.boolean(),
  creator: actorSchema,
  created_at: timestamp,
  updated_at: timestamp,
  progress: z.object({ done: z.number(), total: z.number(), cancelled: z.number(), percent: z.number() }),
});

function mapProject<T extends z.infer<typeof projectFields>>({
  start_date, target_date, workflow_id, uses_default, created_at, updated_at, ...project
}: T) {
  return {
    ...project, startDate: start_date, targetDate: target_date, workflowId: workflow_id, usesDefault: uses_default,
    createdAt: created_at, updatedAt: updated_at,
  };
}

const projectListItemSchema = projectFields.transform(mapProject);
export const ProjectSchema = projectFields.extend({ description: z.string() }).transform(mapProject);
export const ProjectListSchema = z.object({ projects: z.array(projectListItemSchema) });
export const ProjectWorkflowPreviewSchema = z.object({ missing: z.array(statusUsageSchema) });

export type Project = z.infer<typeof ProjectSchema>;
export type ProjectListItem = z.infer<typeof projectListItemSchema>;
export type ProjectList = z.infer<typeof ProjectListSchema> & { truncated: boolean };
export type ProjectStatus = Project["status"];
export type ProjectWorkflowPreview = z.infer<typeof ProjectWorkflowPreviewSchema>;
export type UpdateProjectInput = {
  name?: string;
  icon?: string;
  description?: string;
  status?: Exclude<ProjectStatus, "unknown">;
  priority?: Exclude<Priority, "unknown">;
  lead?: ActorInput | null;
  startDate?: string | null;
  targetDate?: string | null;
};
export type CreateProjectInput = UpdateProjectInput & { name: string; workflowId?: string | null };
export type UpdateProjectWorkflowInput = { workflowId: string | null; remap: StatusRemap };

export function projectBody(input: UpdateProjectInput & { workflowId?: string | null }) {
  return {
    name: input.name, icon: input.icon, description: input.description, status: input.status,
    priority: input.priority, lead: input.lead, start_date: input.startDate, target_date: input.targetDate,
    ...(input.workflowId !== undefined ? { workflow_id: input.workflowId } : {}),
  };
}

export {
  VerificationCheckSchema,
  VerificationPolicySchema,
  verificationPolicyBody,
  type VerificationCheck,
  type VerificationCheckInput,
  type VerificationPolicy,
  type VerificationPolicyInput,
} from "./resource-schema";
