import { z } from "zod";

const statuses = z.enum(["queued", "claimed", "running", "completed", "failed", "cancelled"]);
const timestamp = z.iso.datetime({ offset: true });
const sequence = z.int().nonnegative();

export const RunStatusSchema = z.string().transform((status): z.infer<typeof statuses> | "unknown" =>
  statuses.safeParse(status).data ?? "unknown");

export const RunSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  issue_id: z.string(),
  agent_id: z.string(),
  runtime_id: z.string().nullable(),
  trigger_kind: z.string(),
  triggered_by_type: z.string(),
  triggered_by_id: z.string(),
  status: RunStatusSchema,
  attempt: z.int().positive(),
  retry_of_run_id: z.string().nullable(),
  failure_kind: z.string(),
  failure_message: z.string(),
  session_id: z.string().optional(),
  claimed_at: timestamp.nullable(),
  started_at: timestamp.nullable(),
  finished_at: timestamp.nullable(),
  last_heartbeat_at: timestamp.nullable(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(row => ({
  id: row.id,
  workspaceId: row.workspace_id,
  issueId: row.issue_id,
  agentId: row.agent_id,
  runtimeId: row.runtime_id,
  triggerKind: row.trigger_kind,
  triggeredBy: { type: row.triggered_by_type, id: row.triggered_by_id },
  status: row.status,
  attempt: row.attempt,
  retryOfRunId: row.retry_of_run_id,
  failureKind: row.failure_kind,
  failureMessage: row.failure_message,
  ...(row.session_id === undefined ? {} : { sessionId: row.session_id }),
  claimedAt: row.claimed_at,
  startedAt: row.started_at,
  finishedAt: row.finished_at,
  lastHeartbeatAt: row.last_heartbeat_at,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const RunListSchema = z.object({
  runs: z.array(RunSchema),
  next_cursor: z.string().nullable(),
}).transform(({ runs, next_cursor }) => ({
  runs, ...(next_cursor === null ? {} : { nextCursor: next_cursor }),
}));

export const RunEventSchema = z.object({
  id: z.string().optional(),
  run_id: z.string().optional(),
  seq: z.int().positive(),
  kind: z.string(),
  payload: z.json(),
  created_at: timestamp,
}).transform(({ run_id, created_at, ...row }) => ({
  ...row, ...(run_id === undefined ? {} : { runId: run_id }), createdAt: created_at,
}));

export const RunEventPageSchema = z.object({
  events: z.array(RunEventSchema),
  has_more: z.boolean(),
  next_after_seq: sequence,
}).transform(({ events, has_more, next_after_seq }) => ({
  events, hasMore: has_more, nextAfterSeq: next_after_seq,
}));

export const RunUsageEntrySchema = z.object({
  provider: z.string(),
  model: z.string(),
  input_tokens: z.int().nonnegative(),
  output_tokens: z.int().nonnegative(),
  cache_read_tokens: z.int().nonnegative(),
  cache_write_tokens: z.int().nonnegative(),
  total_tokens: z.int().nonnegative(),
  cost_usd: z.number().nonnegative().nullable(),
  observation_seq: sequence,
  updated_at: timestamp.optional(),
}).transform(row => ({
  provider: row.provider,
  model: row.model,
  inputTokens: row.input_tokens,
  outputTokens: row.output_tokens,
  cacheReadTokens: row.cache_read_tokens,
  cacheWriteTokens: row.cache_write_tokens,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd,
  observationSeq: row.observation_seq,
  ...(row.updated_at === undefined ? {} : { updatedAt: row.updated_at }),
}));

export const RunUsageListSchema = z.object({ usage: z.array(RunUsageEntrySchema) });

export type RunStatus = z.infer<typeof RunStatusSchema>;
export type Run = z.infer<typeof RunSchema>;
export type RunList = z.infer<typeof RunListSchema>;
export type RunEvent = z.infer<typeof RunEventSchema>;
export type RunEventPage = z.infer<typeof RunEventPageSchema>;
export type RunUsageEntry = z.infer<typeof RunUsageEntrySchema>;
export type RunUsageList = z.infer<typeof RunUsageListSchema>;

export type IssueRunListFilters = Omit<RunListFilters, "issueId">;

export interface RunListFilters {
  issueId?: string;
  agentId?: string;
  status?: z.infer<typeof statuses>;
  cursor?: string;
  limit?: number;
}

export interface ListRunEventsInput {
  afterSeq?: number;
  limit?: number;
}
