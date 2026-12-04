import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const AutopilotExecutionModeSchema = z.enum(["create_issue", "run_only"]);
export type AutopilotExecutionMode = z.infer<typeof AutopilotExecutionModeSchema>;

export const AutopilotTriggerKindSchema = z.enum([
  "schedule",
  "webhook",
  "issue_status",
  "comment_phrase",
  "multi",
]);
export type AutopilotTriggerKind = z.infer<typeof AutopilotTriggerKindSchema>;

export const AutopilotStatusTriggerSchema = z.object({
  enabled: z.boolean().optional().default(true),
  from_status_key: z.string().nullish().transform((value) => value ?? ""),
  to_status_key: z.string().nullish().transform((value) => value ?? ""),
}).transform(({ enabled, from_status_key, to_status_key }) => ({
  enabled,
  fromStatusKey: from_status_key,
  toStatusKey: to_status_key,
}));
export type AutopilotStatusTrigger = z.infer<typeof AutopilotStatusTriggerSchema>;

export const AutopilotCommentTriggerSchema = z.object({
  enabled: z.boolean().optional().default(true),
  phrase: z.string().nullish().transform((value) => value ?? ""),
}).transform(({ enabled, phrase }) => ({
  enabled,
  phrase,
}));
export type AutopilotCommentTrigger = z.infer<typeof AutopilotCommentTriggerSchema>;

export const AutopilotConditionsSchema = z.object({
  enable_schedule: z.boolean().optional().default(false),
  enable_webhook: z.boolean().optional().default(false),
  status_trigger: AutopilotStatusTriggerSchema.nullish().transform((value) => value ?? null),
  comment_trigger: AutopilotCommentTriggerSchema.nullish().transform((value) => value ?? null),
}).transform(({ enable_schedule, enable_webhook, status_trigger, comment_trigger }) => ({
  enableSchedule: enable_schedule,
  enableWebhook: enable_webhook,
  statusTrigger: status_trigger,
  commentTrigger: comment_trigger,
}));
export type AutopilotConditions = z.infer<typeof AutopilotConditionsSchema>;

export const AutopilotTriggerSourceSchema = z.enum([
  "schedule",
  "webhook",
  "status_change",
  "comment_phrase",
  "manual",
]);
export type AutopilotTriggerSource = z.infer<typeof AutopilotTriggerSourceSchema>;

export const AutopilotSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  name: z.string(),
  description: z.string().nullish().transform((value) => value ?? ""),
  execution_mode: z.string().nullish().transform((value): AutopilotExecutionMode =>
    value === "run_only" ? "run_only" : "create_issue"),
  run_chat_id: z.string().nullish().transform((value) => value ?? null),
  trigger_kind: AutopilotTriggerKindSchema,
  enabled: z.boolean().optional().default(true),
  cron_expression: z.string().nullish().transform((value) => value ?? ""),
  timezone: z.string().nullish().transform((value) => value ?? "UTC"),
  webhook_token: z.string().nullish().transform((value) => value ?? ""),
  payload_filter_path: z.string().nullish().transform((value) => value ?? ""),
  payload_filter_value: z.string().nullish().transform((value) => value ?? ""),
  conditions: AutopilotConditionsSchema.nullish().transform((value) => value ?? null),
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
  execution_mode,
  run_chat_id,
  trigger_kind,
  cron_expression,
  webhook_token,
  payload_filter_path,
  payload_filter_value,
  conditions,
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
  executionMode: execution_mode,
  runChatId: run_chat_id,
  triggerKind: trigger_kind,
  cronExpression: cron_expression,
  webhookToken: webhook_token,
  payloadFilterPath: payload_filter_path,
  payloadFilterValue: payload_filter_value,
  conditions,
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
  trigger_source: AutopilotTriggerSourceSchema.nullish(),
  source_issue_id: z.string().nullish().transform((value) => value ?? null),
  source_comment_id: z.string().nullish().transform((value) => value ?? null),
  status: z.string(),
  issue_id: z.string().nullish().transform((value) => value ?? null),
  issue_identifier: z.string().nullish().transform((value) => value ?? ""),
  chat_id: z.string().nullish().transform((value) => value ?? null),
  run_id: z.string().nullish().transform((value) => value ?? null),
  error_message: z.string().nullish().transform((value) => value ?? ""),
  created_at: timestamp,
}).transform(({
  workspace_id,
  autopilot_id,
  source,
  trigger_source,
  source_issue_id,
  source_comment_id,
  issue_id,
  issue_identifier,
  chat_id,
  run_id,
  error_message,
  created_at,
  ...run
}) => {
  const fallbackSource = AutopilotTriggerSourceSchema.safeParse(source).data ?? "manual";
  const resolvedTriggerSource = trigger_source ?? fallbackSource;
  return {
    ...run,
    workspaceId: workspace_id,
    autopilotId: autopilot_id,
    source: source || resolvedTriggerSource,
    triggerSource: resolvedTriggerSource,
    sourceIssueId: source_issue_id,
    sourceCommentId: source_comment_id,
    issueId: issue_id,
    issueIdentifier: issue_identifier,
    chatId: chat_id,
    runId: run_id,
    errorMessage: error_message,
    createdAt: created_at,
  };
});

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

export interface AutopilotStatusTriggerInput {
  enabled: boolean;
  from_status_key?: string;
  fromStatusKey?: string;
  to_status_key?: string;
  toStatusKey?: string;
}

export interface AutopilotCommentTriggerInput {
  enabled: boolean;
  phrase: string;
}

export interface AutopilotConditionsInput {
  enable_schedule?: boolean;
  enableSchedule?: boolean;
  enable_webhook?: boolean;
  enableWebhook?: boolean;
  status_trigger?: AutopilotStatusTriggerInput | null;
  statusTrigger?: AutopilotStatusTriggerInput | null;
  comment_trigger?: AutopilotCommentTriggerInput | null;
  commentTrigger?: AutopilotCommentTriggerInput | null;
}

export interface CreateAutopilotInput {
  name: string;
  description?: string;
  executionMode?: AutopilotExecutionMode;
  triggerKind: AutopilotTriggerKind;
  enabled?: boolean;
  cronExpression?: string;
  timezone?: string;
  payloadFilterPath?: string;
  payloadFilterValue?: string;
  conditions?: AutopilotConditionsInput | null;
  projectId?: string | null;
  assigneeType?: string;
  assigneeId?: string | null;
  issueTitleTemplate?: string;
  issueDescriptionTemplate?: string;
}

export type UpdateAutopilotInput = Partial<CreateAutopilotInput>;

export function autopilotConditionsBody(conditions: AutopilotConditionsInput | null) {
  if (conditions === null) return null;
  const enableSchedule = conditions.enable_schedule ?? conditions.enableSchedule;
  const enableWebhook = conditions.enable_webhook ?? conditions.enableWebhook;
  const statusTrigger = conditions.status_trigger !== undefined ? conditions.status_trigger : conditions.statusTrigger;
  const commentTrigger = conditions.comment_trigger !== undefined ? conditions.comment_trigger : conditions.commentTrigger;

  return {
    ...(enableSchedule !== undefined ? { enable_schedule: enableSchedule } : {}),
    ...(enableWebhook !== undefined ? { enable_webhook: enableWebhook } : {}),
    ...(statusTrigger !== undefined
      ? {
          status_trigger: statusTrigger === null
            ? null
            : {
                enabled: statusTrigger.enabled,
                ...((statusTrigger.from_status_key ?? statusTrigger.fromStatusKey)
                  ? { from_status_key: statusTrigger.from_status_key ?? statusTrigger.fromStatusKey }
                  : {}),
                to_status_key: statusTrigger.to_status_key ?? statusTrigger.toStatusKey ?? "",
              },
        }
      : {}),
    ...(commentTrigger !== undefined
      ? {
          comment_trigger: commentTrigger === null
            ? null
            : {
                enabled: commentTrigger.enabled,
                phrase: commentTrigger.phrase,
              },
        }
      : {}),
  };
}

export function createAutopilotBody(input: CreateAutopilotInput) {
  return {
    name: input.name,
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.executionMode !== undefined ? { execution_mode: input.executionMode } : {}),
    trigger_kind: input.triggerKind,
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
    ...(input.cronExpression !== undefined ? { cron_expression: input.cronExpression } : {}),
    ...(input.timezone !== undefined ? { timezone: input.timezone } : {}),
    ...(input.payloadFilterPath !== undefined ? { payload_filter_path: input.payloadFilterPath } : {}),
    ...(input.payloadFilterValue !== undefined ? { payload_filter_value: input.payloadFilterValue } : {}),
    ...(input.conditions !== undefined ? { conditions: autopilotConditionsBody(input.conditions) } : {}),
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
    ...(input.assigneeType !== undefined ? { assignee_type: input.assigneeType } : {}),
    ...(input.assigneeId !== undefined ? { assignee_id: input.assigneeId } : {}),
    ...(input.issueTitleTemplate !== undefined ? { issue_title_template: input.issueTitleTemplate } : {}),
    ...(input.issueDescriptionTemplate !== undefined
      ? { issue_description_template: input.issueDescriptionTemplate }
      : {}),
  };
}

export function updateAutopilotBody(input: UpdateAutopilotInput) {
  return {
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.executionMode !== undefined ? { execution_mode: input.executionMode } : {}),
    ...(input.triggerKind !== undefined ? { trigger_kind: input.triggerKind } : {}),
    ...(input.enabled !== undefined ? { enabled: input.enabled } : {}),
    ...(input.cronExpression !== undefined ? { cron_expression: input.cronExpression } : {}),
    ...(input.timezone !== undefined ? { timezone: input.timezone } : {}),
    ...(input.payloadFilterPath !== undefined ? { payload_filter_path: input.payloadFilterPath } : {}),
    ...(input.payloadFilterValue !== undefined ? { payload_filter_value: input.payloadFilterValue } : {}),
    ...(input.conditions !== undefined ? { conditions: autopilotConditionsBody(input.conditions) } : {}),
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
    ...(input.assigneeType !== undefined ? { assignee_type: input.assigneeType } : {}),
    ...(input.assigneeId !== undefined ? { assignee_id: input.assigneeId } : {}),
    ...(input.issueTitleTemplate !== undefined ? { issue_title_template: input.issueTitleTemplate } : {}),
    ...(input.issueDescriptionTemplate !== undefined
      ? { issue_description_template: input.issueDescriptionTemplate }
      : {}),
  };
}
