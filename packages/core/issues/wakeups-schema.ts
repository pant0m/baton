import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const WAKEUP_STATUSES = ["pending", "fired", "cancelled", "failed"] as const;
export const WakeupStatusSchema = withUnknown(WAKEUP_STATUSES);
export type WakeupStatus = z.infer<typeof WakeupStatusSchema>;

export const WakeupActorTypeSchema = withUnknown(["member", "agent", "squad"]);
export type WakeupActorType = z.infer<typeof WakeupActorTypeSchema>;

const WakeupConditionSchema = z.object({
  type: withUnknown(["issue_status", "children_done", "pull_request", "run_finished", "member_comment"]).default("unknown"),
  issue_id: z.string().nullable().default(null),
  issue_identifier: z.string().default(""),
  issue_title: z.string().default(""),
  statuses: z.array(z.string()).nullish().transform(values => values ?? []),
  pr_states: z.array(z.string()).nullish().transform(values => values ?? []),
  run_id: z.string().nullable().default(null),
  member_id: z.string().nullable().default(null),
}).transform(row => ({
  type: row.type,
  issueId: row.issue_id,
  issueIdentifier: row.issue_identifier,
  issueTitle: row.issue_title,
  statuses: row.statuses,
  prStates: row.pr_states,
  runId: row.run_id,
  memberId: row.member_id,
}));

export const WakeupSchema = z
  .object({
    id: z.string(),
    workspace_id: z.string(),
    issue_id: z.string().nullish().transform(value => value ?? null),
    chat_id: z.string().nullish().transform(value => value ?? null),
    agent_id: z.string(),
    created_by_type: WakeupActorTypeSchema.nullish().transform(value => value ?? "unknown"),
    created_by_id: z.string().nullish().transform(value => value ?? ""),
    prompt: z.string(),
    kind: withUnknown(["time", "condition"]).default("time"),
    condition: WakeupConditionSchema.nullable().default(null),
    fired_reason: withUnknown(["", "time", "condition_met", "deadline"]).default(""),
    observed: z.string().default(""),
    created_run_id: z.string().nullable().default(null),
    fire_at: timestamp,
    status: WakeupStatusSchema,
    fired_run_id: z.string().nullish().transform(value => value ?? null),
    failure_reason: z.string().nullish().transform(value => value ?? ""),
    created_at: timestamp,
    updated_at: timestamp,
  })
  .transform(({
    workspace_id,
    issue_id,
    chat_id,
    agent_id,
    created_by_type,
    created_by_id,
    fire_at,
    fired_run_id,
    fired_reason,
    created_run_id,
    failure_reason,
    created_at,
    updated_at,
    ...wakeup
  }) => ({
    ...wakeup,
    workspaceId: workspace_id,
    issueId: issue_id,
    chatId: chat_id,
    agentId: agent_id,
    createdByType: created_by_type,
    createdById: created_by_id,
    fireAt: fire_at,
    firedRunId: fired_run_id,
    firedReason: fired_reason,
    createdRunId: created_run_id,
    failureReason: failure_reason,
    createdAt: created_at,
    updatedAt: updated_at,
  }));

export type Wakeup = z.infer<typeof WakeupSchema>;

export const WakeupListSchema = z.object({
  wakeups: z.array(WakeupSchema).nullish().transform(items => items ?? []),
});
export type WakeupList = z.infer<typeof WakeupListSchema>;

export const DeleteWakeupResultSchema = z.object({
  deleted: z.boolean().optional().default(true),
});
export type DeleteWakeupResult = z.infer<typeof DeleteWakeupResultSchema>;

const WakeupEnvelopeSchema = z
  .object({ wakeup: WakeupSchema })
  .transform(({ wakeup }) => wakeup);

export function parseWakeupResponse(data: unknown): Wakeup {
  const envelope = WakeupEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return WakeupSchema.parse(data);
}

export interface CreateIssueWakeupInput {
  fireAt?: string;
  delayMinutes?: number;
  prompt: string;
  agentId?: string;
}

export function createIssueWakeupBody(input: CreateIssueWakeupInput) {
  return {
    ...(input.fireAt !== undefined ? { fire_at: input.fireAt } : {}),
    ...(input.delayMinutes !== undefined ? { delay_minutes: input.delayMinutes } : {}),
    prompt: input.prompt,
    ...(input.agentId !== undefined ? { agent_id: input.agentId } : {}),
  };
}

export interface CreateChatWakeupInput {
  fireAt?: string;
  delayMinutes?: number;
  prompt: string;
}

export function createChatWakeupBody(input: CreateChatWakeupInput) {
  return {
    ...(input.fireAt !== undefined ? { fire_at: input.fireAt } : {}),
    ...(input.delayMinutes !== undefined ? { delay_minutes: input.delayMinutes } : {}),
    prompt: input.prompt,
  };
}

export interface UpdateWakeupInput {
  fireAt?: string;
  delayMinutes?: number;
  prompt?: string;
  status?: "cancelled" | "pending";
}

export function updateWakeupBody(input: UpdateWakeupInput) {
  return {
    ...(input.fireAt !== undefined ? { fire_at: input.fireAt } : {}),
    ...(input.delayMinutes !== undefined ? { delay_minutes: input.delayMinutes } : {}),
    ...(input.prompt !== undefined ? { prompt: input.prompt } : {}),
    ...(input.status !== undefined ? { status: input.status } : {}),
  };
}
