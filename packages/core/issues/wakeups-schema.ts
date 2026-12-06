import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const WAKEUP_STATUSES = ["pending", "fired", "cancelled", "failed", "expired"] as const;
export const WakeupStatusSchema = withUnknown(WAKEUP_STATUSES);
export type WakeupStatus = z.infer<typeof WakeupStatusSchema>;

export const WakeupActorTypeSchema = withUnknown(["member", "agent", "squad"]);
export type WakeupActorType = z.infer<typeof WakeupActorTypeSchema>;

const conditionTypes = ["issue_status", "issue_assignee", "issue_label", "children_done", "pull_request", "run_finished", "member_comment", "periodic", "review_decided"] as const;
const outcomes = ["completed", "failed", "cancelled"] as const;
export type WakeupOutcome = typeof outcomes[number];
export type WakeupMode = "once" | "repeat";
export type WakeupDeadlineAction = "wake" | "end";
export const MAX_WAKEUP_FIRES = 200;
export const DEFAULT_WAKEUP_FIRES = 20;
/** The longest check interval the server accepts for a periodic wakeup: one week. */
export const MAX_WAKEUP_INTERVAL_MINUTES = 7 * 24 * 60;

export const WakeupConditionSchema = z.object({
  type: withUnknown(conditionTypes).default("unknown"),
  issue_id: z.string().nullable().default(null),
  issue_identifier: z.string().default(""),
  issue_title: z.string().default(""),
  statuses: z.array(z.string()).nullish().transform(values => values ?? []),
  pr_states: z.array(z.string()).nullish().transform(values => values ?? []),
  run_id: z.string().nullable().default(null),
  member_id: z.string().nullable().default(null),
  agent_id: z.string().nullable().default(null),
  outcomes: z.array(withUnknown(outcomes)).default([]),
  assignee_type: WakeupActorTypeSchema.default("unknown"),
  assignee_id: z.string().nullable().default(null),
  label_id: z.string().nullable().default(null),
  interval_minutes: z.number().int().default(0),
  daily_time: z.string().default(""),
  time_zone: z.string().default(""),
}).transform(row => ({
  type: row.type,
  issueId: row.issue_id,
  issueIdentifier: row.issue_identifier,
  issueTitle: row.issue_title,
  statuses: row.statuses,
  prStates: row.pr_states,
  runId: row.run_id,
  memberId: row.member_id,
  agentId: row.agent_id,
  outcomes: row.outcomes,
  assigneeType: row.assignee_type,
  assigneeId: row.assignee_id,
  labelId: row.label_id,
  intervalMinutes: row.interval_minutes,
  dailyTime: row.daily_time,
  timeZone: row.time_zone,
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
    summary: z.string().default(""),
    kind: withUnknown(["time", "condition"]).default("time"),
    condition: WakeupConditionSchema.nullable().default(null),
    mode: withUnknown(["once", "repeat"]).default("once"),
    max_fires: z.number().int().default(1),
    fire_count: z.number().int().optional(),
    deadline_action: withUnknown(["wake", "end"]).default("wake"),
    next_fire_at: timestamp.nullable().default(null),
    fired_reason: withUnknown(["", "time", "condition_met", "deadline", "manual", "periodic"]).default(""),
    observed: z.string().default(""),
    created_run_id: z.string().nullable().default(null),
    fire_at: timestamp,
    status: WakeupStatusSchema,
    fired_run_id: z.string().nullish().transform(value => value ?? null),
    failure_reason: z.string().nullish().transform(value => value ?? ""),
    last_checkin_at: timestamp.nullable().default(null),
    last_checkin_note: z.string().nullish().transform(value => value ?? ""),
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
    max_fires,
    fire_count,
    deadline_action,
    next_fire_at,
    fired_reason,
    created_run_id,
    failure_reason,
    last_checkin_at,
    last_checkin_note,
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
    maxFires: max_fires,
    fireCount: fire_count ?? (wakeup.status === "fired" ? 1 : 0),
    deadlineAction: deadline_action,
    nextFireAt: next_fire_at,
    firedReason: fired_reason,
    createdRunId: created_run_id,
    failureReason: failure_reason,
    lastCheckinAt: last_checkin_at,
    lastCheckinNote: last_checkin_note,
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

export interface WakeupConditionInput {
  type: typeof conditionTypes[number];
  issue?: string;
  statuses?: string[];
  prStates?: ("merged" | "closed" | "checks_finished")[];
  runId?: string;
  memberId?: string;
  agentId?: string;
  outcomes?: WakeupOutcome[];
  assigneeType?: "member" | "agent" | "squad";
  assigneeId?: string;
  labelId?: string;
  intervalMinutes?: number;
  dailyTime?: string;
  timeZone?: string;
}

export interface CreateChatWakeupInput {
  fireAt?: string;
  delayMinutes?: number;
  prompt: string;
  summary?: string;
  condition?: WakeupConditionInput;
  mode?: WakeupMode;
  maxFires?: number;
  deadlineAction?: WakeupDeadlineAction;
}

export interface CreateIssueWakeupInput extends CreateChatWakeupInput {
  agentId?: string;
}

export function createIssueWakeupBody(input: CreateIssueWakeupInput) {
  return { ...createChatWakeupBody(input), ...(input.agentId !== undefined ? { agent_id: input.agentId } : {}) };
}

export function createChatWakeupBody(input: CreateChatWakeupInput) {
  const c = input.condition;
  return {
    fire_at: input.fireAt,
    delay_minutes: input.delayMinutes,
    prompt: input.prompt,
    ...(input.summary === undefined ? {} : { summary: input.summary }),
    mode: input.mode,
    max_fires: input.maxFires,
    deadline_action: input.deadlineAction,
    condition: c && {
      type: c.type, issue: c.issue, statuses: c.statuses, pr_states: c.prStates, run_id: c.runId,
      member_id: c.memberId, agent_id: c.agentId, outcomes: c.outcomes, assignee_type: c.assigneeType,
      assignee_id: c.assigneeId, label_id: c.labelId, interval_minutes: c.intervalMinutes,
      daily_time: c.dailyTime, time_zone: c.timeZone,
    },
  };
}

export interface UpdateWakeupInput {
  fireAt?: string;
  delayMinutes?: number;
  prompt?: string;
  status?: "cancelled" | "pending";
  wakeNow?: boolean;
  intervalMinutes?: number;
}

export function updateWakeupBody(input: UpdateWakeupInput) {
  return {
    ...(input.fireAt !== undefined ? { fire_at: input.fireAt } : {}),
    ...(input.delayMinutes !== undefined ? { delay_minutes: input.delayMinutes } : {}),
    ...(input.prompt !== undefined ? { prompt: input.prompt } : {}),
    ...(input.wakeNow !== undefined ? { wake_now: input.wakeNow } : {}),
    ...(input.status !== undefined ? { status: input.status } : {}),
    ...(input.intervalMinutes !== undefined ? { interval_minutes: input.intervalMinutes } : {}),
  };
}
