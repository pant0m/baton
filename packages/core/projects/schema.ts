import { z } from "zod";
import { actorSchema, date, prioritySchema, statusUsageSchema, timestamp, withUnknown, type ActorInput, type Priority } from "../api/work-fields";
import type { StatusRemap } from "../workflows/schema";

export const ProjectVisibilitySchema = z.enum(["workspace", "private"]);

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
  folder_id: z.string().nullish().transform(value => value ?? null),
  visibility: ProjectVisibilitySchema.nullish().transform(value => value ?? "workspace"),
  member_count: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  creator: actorSchema,
  created_at: timestamp,
  updated_at: timestamp,
  archived_at: timestamp.nullish().transform(value => value ?? null),
  archived_by: z.string().nullish().transform(value => value ?? null),
  progress: z.object({ done: z.number(), total: z.number(), cancelled: z.number(), percent: z.number() }),
});

function mapProject<T extends z.infer<typeof projectFields>>({
  start_date, target_date, workflow_id, folder_id, member_count, created_at, updated_at, archived_at, archived_by, ...project
}: T) {
  return {
    ...project, startDate: start_date, targetDate: target_date, workflowId: workflow_id, folderId: folder_id,
    memberCount: member_count, createdAt: created_at, updatedAt: updated_at,
    archivedAt: archived_at, archivedBy: archived_by,
  };
}

export const ProjectListItemSchema = projectFields.transform(mapProject);
export const ProjectSchema = projectFields.extend({ description: z.string() }).transform(mapProject);
export const ProjectArchiveResultSchema = projectFields.extend({
  description: z.string(),
  paused_autopilot_ids: z.array(z.string()).nullish().transform(ids => ids ?? []),
}).transform(({ paused_autopilot_ids, ...rest }) => ({
  project: mapProject(rest),
  pausedAutopilotIds: paused_autopilot_ids,
}));
export const ProjectSubscriptionSchema = z.object({
  subscribed: z.boolean().nullish().transform(value => value ?? false),
  subscriber_count: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
}).transform(({ subscribed, subscriber_count }) => ({
  subscribed,
  subscriberCount: subscriber_count,
}));
export const ProjectProgressPointSchema = z.object({
  week_start: z.string(),
  scope: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  completed: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
}).transform(({ week_start, scope, completed }) => ({
  weekStart: week_start,
  scope,
  completed,
}));
export const ProjectProgressTrendSchema = z.object({
  points: z.array(ProjectProgressPointSchema).nullish().transform(items => items ?? []),
  forecast_completion_date: date.optional().transform(value => value ?? null),
  weekly_completion_rate: z.number().nullish().transform(value => value ?? null),
}).transform(({ points, forecast_completion_date, weekly_completion_rate }) => ({
  points,
  forecastCompletionDate: forecast_completion_date,
  weeklyCompletionRate: weekly_completion_rate,
}));
export const ProjectFolderSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  name: z.string(),
  position: z.number().int().nonnegative().nullish().transform(value => value ?? 0),
  created_by: z.string().nullish().transform(value => value ?? ""),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({ workspace_id, created_by, created_at, updated_at, ...folder }) => ({
  ...folder,
  workspaceId: workspace_id,
  createdBy: created_by,
  createdAt: created_at,
  updatedAt: updated_at,
}));
export const ProjectFolderListSchema = z.object({
  folders: z.array(ProjectFolderSchema).nullish().transform(items => items ?? []),
});
export const ProjectListSchema = z.object({ projects: z.array(ProjectListItemSchema) });
export const ProjectWorkflowPreviewSchema = z.object({ missing: z.array(statusUsageSchema) });

export const ProjectMemberSchema = z.object({
  project_id: z.string(),
  user_id: z.string(),
  role: z.string().nullish().transform(value => value ?? "member"),
  name: z.string().nullish().transform(value => value ?? ""),
  email: z.string().nullish().transform(value => value ?? ""),
  avatar: z.string().nullish().transform(value => value ?? ""),
  added_by: z.string().nullish().transform(value => value ?? null),
  created_at: z.string().nullish().transform(value => value ?? ""),
}).transform(row => ({
  projectId: row.project_id,
  userId: row.user_id,
  role: row.role,
  name: row.name,
  email: row.email,
  avatar: row.avatar,
  addedBy: row.added_by,
  createdAt: row.created_at,
}));

export const ProjectMemberListSchema = z.object({
  members: z.array(ProjectMemberSchema).nullish().transform(items => items ?? []),
});

const ProjectMemberEnvelopeSchema = z.object({
  member: ProjectMemberSchema,
}).transform(({ member }) => member);

export function parseProjectMemberResponse(data: unknown): ProjectMember {
  const envelope = ProjectMemberEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return ProjectMemberSchema.parse(data);
}

export type ProjectVisibility = z.infer<typeof ProjectVisibilitySchema>;
export type Project = z.infer<typeof ProjectSchema>;
export type ProjectArchiveResult = z.infer<typeof ProjectArchiveResultSchema>;
export type ProjectSubscription = z.infer<typeof ProjectSubscriptionSchema>;
export type ProjectProgressPoint = z.infer<typeof ProjectProgressPointSchema>;
export type ProjectProgressTrend = z.infer<typeof ProjectProgressTrendSchema>;
export type ProjectFolder = z.infer<typeof ProjectFolderSchema>;
export type ProjectFolderList = z.infer<typeof ProjectFolderListSchema>;
export type ProjectListItem = z.infer<typeof ProjectListItemSchema>;
export type ProjectList = z.infer<typeof ProjectListSchema> & { truncated: boolean };
export type ProjectStatus = Project["status"];
export type ProjectWorkflowPreview = z.infer<typeof ProjectWorkflowPreviewSchema>;
export type ProjectMember = z.infer<typeof ProjectMemberSchema>;
export type ProjectMemberList = z.infer<typeof ProjectMemberListSchema>;

export interface AddProjectMemberInput {
  userId: string;
  role?: string;
}

export function addProjectMemberBody(input: AddProjectMemberInput) {
  return {
    user_id: input.userId,
    ...(input.role !== undefined ? { role: input.role } : {}),
  };
}

export type UpdateProjectInput = {
  name?: string;
  icon?: string;
  description?: string;
  status?: Exclude<ProjectStatus, "unknown">;
  priority?: Exclude<Priority, "unknown">;
  lead?: ActorInput | null;
  startDate?: string | null;
  targetDate?: string | null;
  visibility?: ProjectVisibility;
  folderId?: string | null;
};
export type CreateProjectInput = UpdateProjectInput & { name: string; workflowId?: string | null };
export type UpdateProjectWorkflowInput = { workflowId: string | null; remap: StatusRemap };
export type CreateProjectFolderInput = { name: string; position?: number };
export type UpdateProjectFolderInput = { name?: string; position?: number };

export function projectBody(input: UpdateProjectInput & { workflowId?: string | null }) {
  return {
    name: input.name, icon: input.icon, description: input.description, status: input.status,
    priority: input.priority, lead: input.lead, start_date: input.startDate, target_date: input.targetDate,
    ...(input.visibility !== undefined ? { visibility: input.visibility } : {}),
    ...(input.workflowId !== undefined ? { workflow_id: input.workflowId } : {}),
    ...(input.folderId !== undefined ? { folder_id: input.folderId } : {}),
  };
}

export function createProjectFolderBody(input: CreateProjectFolderInput) {
  return {
    name: input.name,
    ...(input.position !== undefined ? { position: input.position } : {}),
  };
}

export function updateProjectFolderBody(input: UpdateProjectFolderInput) {
  return {
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.position !== undefined ? { position: input.position } : {}),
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
