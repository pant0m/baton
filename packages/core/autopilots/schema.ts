import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const AutopilotSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  name: z.string(),
  description: z.string().nullish().transform((value) => value ?? ""),
  trigger_kind: z.string(),
  enabled: z.boolean().optional().default(true),
  cron_expression: z.string().nullish().transform((value) => value ?? ""),
  timezone: z.string().nullish().transform((value) => value ?? "UTC"),
  webhook_token: z.string().nullish().transform((value) => value ?? ""),
  payload_filter_path: z.string().nullish().transform((value) => value ?? ""),
  payload_filter_value: z.string().nullish().transform((value) => value ?? ""),
  project_id: z.string().nullish().transform((value) => value ?? null),
  assignee_type: z.string().nullish().transform((value) => value ?? ""),
  assignee_id: z.string().nullish().transform((value) => value ?? null),
  issue_title_template: z.string().nullish().transform((value) => value ?? ""),
  issue_description_template: z.string().nullish().transform((value) => value ?? ""),
  last_run_at: timestamp.nullish().transform((value) => value ?? null),
  next_run_at: timestamp.nullish().transform((value) => value ?? null),
  run_count: z.number().int().nonnegative().optional().default(0),
  created_by: z.string().nullish().transform((value) => value ?? ""),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({
  workspace_id,
  trigger_kind,
  cron_expression,
  webhook_token,
  payload_filter_path,
  payload_filter_value,
  project_id,
  assignee_type,
  assignee_id,
  issue_title_template,
  issue_description_template,
  last_run_at,
  next_run_at,
  run_count,
  created_by,
  created_at,
  updated_at,
  ...autopilot
}) => ({
  ...autopilot,
  workspaceId: workspace_id,
  triggerKind: trigger_kind,
  cronExpression: cron_expression,
  webhookToken: webhook_token,
  payloadFilterPath: payload_filter_path,
  payloadFilterValue: payload_filter_value,
  projectId: project_id,
  assigneeType: assignee_type,
  assigneeId: assignee_id,
  issueTitleTemplate: issue_title_template,
  issueDescriptionTemplate: issue_description_template,
  lastRunAt: last_run_at,
  nextRunAt: next_run_at,
  runCount: run_count,
  createdBy: created_by,
  createdAt: created_at,
  updatedAt: updated_at,
}));

export const AutopilotListSchema = z.object({
  autopilots: z.array(AutopilotSchema).nullish().transform((items) => items ?? []),
});

export const AutopilotRunSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  autopilot_id: z.string(),
  source: z.string().nullish().transform((value) => value ?? ""),
  status: z.string(),
  issue_id: z.string().nullish().transform((value) => value ?? null),
  issue_identifier: z.string().nullish().transform((value) => value ?? ""),
  error_message: z.string().nullish().transform((value) => value ?? ""),
  created_at: timestamp,
}).transform(({
  workspace_id,
  autopilot_id,
  issue_id,
  issue_identifier,
  error_message,
  created_at,
  ...run
}) => ({
  ...run,
  workspaceId: workspace_id,
  autopilotId: autopilot_id,
  issueId: issue_id,
  issueIdentifier: issue_identifier,
  errorMessage: error_message,
  createdAt: created_at,
}));

export const AutopilotRunListSchema = z.object({
  runs: z.array(AutopilotRunSchema).nullish().transform((runs) => runs ?? []),
});

export const CronPreviewSchema = z.object({
  valid: z.boolean(),
  next_runs: z.array(z.string()).nullish().transform((runs) => runs ?? []),
  error: z.string().nullish().transform((value) => value ?? ""),
}).transform(({ valid, next_runs, error }) => ({
  valid,
  nextRuns: next_runs,
  error,
}));

const AutopilotEnvelopeSchema = z.object({ autopilot: AutopilotSchema }).transform(({ autopilot }) => autopilot);
const AutopilotRunEnvelopeSchema = z.object({ run: AutopilotRunSchema }).transform(({ run }) => run);

export function parseAutopilotResponse(data: unknown): Autopilot {
  const envelope = AutopilotEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return AutopilotSchema.parse(data);
}

export function parseAutopilotRunResponse(data: unknown): AutopilotRun {
  const envelope = AutopilotRunEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return AutopilotRunSchema.parse(data);
}

export type Autopilot = z.infer<typeof AutopilotSchema>;
export type AutopilotList = z.infer<typeof AutopilotListSchema>;
export type AutopilotRun = z.infer<typeof AutopilotRunSchema>;
export type AutopilotRunList = z.infer<typeof AutopilotRunListSchema>;
export type CronPreview = z.infer<typeof CronPreviewSchema>;

export interface CreateAutopilotInput {
  name: string;
  description?: string;
  triggerKind: string;
  enabled?: boolean;
  cronExpression?: string;
  timezone?: string;
  payloadFilterPath?: string;
  payloadFilterValue?: string;
  projectId?: string | null;
  assigneeType?: string;
  assigneeId?: string | null;
  issueTitleTemplate: string;
  issueDescriptionTemplate?: string;
}

export type UpdateAutopilotInput = Partial<CreateAutopilotInput>;

export function createAutopilotBody(input: CreateAutopilotInput) {
  return {
    name: input.name,
    ...(input.description !== undefined ? { description: input.description } : {}),
    trigger_kind: input.triggerKind,
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
    ...(input.cronExpression !== undefined ? { cron_expression: input.cronExpression } : {}),
    ...(input.timezone !== undefined ? { timezone: input.timezone } : {}),
    ...(input.payloadFilterPath !== undefined ? { payload_filter_path: input.payloadFilterPath } : {}),
    ...(input.payloadFilterValue !== undefined ? { payload_filter_value: input.payloadFilterValue } : {}),
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
    ...(input.assigneeType !== undefined ? { assignee_type: input.assigneeType } : {}),
    ...(input.assigneeId !== undefined ? { assignee_id: input.assigneeId } : {}),
    issue_title_template: input.issueTitleTemplate,
    ...(input.issueDescriptionTemplate !== undefined
      ? { issue_description_template: input.issueDescriptionTemplate }
      : {}),
  };
}

export function updateAutopilotBody(input: UpdateAutopilotInput) {
  return {
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.triggerKind !== undefined ? { trigger_kind: input.triggerKind } : {}),
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
    ...(input.cronExpression !== undefined ? { cron_expression: input.cronExpression } : {}),
    ...(input.timezone !== undefined ? { timezone: input.timezone } : {}),
    ...(input.payloadFilterPath !== undefined ? { payload_filter_path: input.payloadFilterPath } : {}),
    ...(input.payloadFilterValue !== undefined ? { payload_filter_value: input.payloadFilterValue } : {}),
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
    ...(input.assigneeType !== undefined ? { assignee_type: input.assigneeType } : {}),
    ...(input.assigneeId !== undefined ? { assignee_id: input.assigneeId } : {}),
    ...(input.issueTitleTemplate !== undefined ? { issue_title_template: input.issueTitleTemplate } : {}),
    ...(input.issueDescriptionTemplate !== undefined
      ? { issue_description_template: input.issueDescriptionTemplate }
      : {}),
  };
}
