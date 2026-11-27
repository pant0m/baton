import { z } from "zod";
import { withUnknown } from "../api/work-fields";

const statuses = z.enum(["queued", "claimed", "running", "completed", "failed", "cancelled"]);
const timestamp = z.iso.datetime({ offset: true });
const sequence = z.int().nonnegative();

export const RunStatusSchema = z.string().transform((status): z.infer<typeof statuses> | "unknown" =>
  statuses.safeParse(status).data ?? "unknown");

export const RunScopeSchema = withUnknown(["issue", "chat"]);
export const RunModeSchema = withUnknown(["json", "rpc"]);

export const RunSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  scope: RunScopeSchema.optional(),
  issue_id: z.string().nullish(),
  chat_id: z.string().nullish(),
  squad_id: z.string().nullish(),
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
  branch_name: z.string().optional().default(""),
  leftover_ref: z.string().optional().default(""),
  steerable: z.boolean().default(false),
  run_mode: RunModeSchema.optional(),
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
  scope: row.scope ?? (row.chat_id ? "chat" : "issue"),
  issueId: row.issue_id ?? null,
  chatId: row.chat_id ?? null,
  squadId: row.squad_id ?? null,
  agentId: row.agent_id,
  runtimeId: row.runtime_id,
  triggerKind: row.trigger_kind,
  triggeredBy: { type: row.triggered_by_type, id: row.triggered_by_id },
  status: row.status,
  attempt: row.attempt,
  retryOfRunId: row.retry_of_run_id,
  failureKind: row.failure_kind,
  failureMessage: row.failure_message,
  branchName: row.branch_name,
  leftoverRef: row.leftover_ref,
  steerable: row.steerable,
  runMode: row.run_mode ?? "json",
  ...(row.session_id === undefined ? {} : { sessionId: row.session_id }),
  claimedAt: row.claimed_at,
  startedAt: row.started_at,
  finishedAt: row.finished_at,
  lastHeartbeatAt: row.last_heartbeat_at,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const RunSummarySchema = z.object({
  id: z.string(),
  workspace_id: z.string().optional(),
  scope: RunScopeSchema.optional(),
  issue_id: z.string().nullish(),
  chat_id: z.string().nullish(),
  squad_id: z.string().nullish(),
  agent_id: z.string(),
  runtime_id: z.string().nullish(),
  trigger_kind: z.string().default(""),
  status: RunStatusSchema,
  attempt: z.int().positive().default(1),
  steerable: z.boolean().default(false),
  run_mode: RunModeSchema.optional(),
  created_at: timestamp.optional(),
  updated_at: timestamp.optional(),
}).transform(row => ({
  id: row.id,
  ...(row.workspace_id === undefined ? {} : { workspaceId: row.workspace_id }),
  scope: row.scope ?? (row.chat_id ? "chat" : "issue"),
  issueId: row.issue_id ?? null,
  chatId: row.chat_id ?? null,
  squadId: row.squad_id ?? null,
  agentId: row.agent_id,
  runtimeId: row.runtime_id ?? null,
  triggerKind: row.trigger_kind,
  status: row.status,
  attempt: row.attempt,
  steerable: row.steerable,
  runMode: row.run_mode ?? "json",
  ...(row.created_at === undefined ? {} : { createdAt: row.created_at }),
  ...(row.updated_at === undefined ? {} : { updatedAt: row.updated_at }),
}));

export const RunInputKindSchema = withUnknown([
  "initial_comment",
  "coalesced_comment",
  "followup_comment",
  "restart_comment",
  "steer_comment",
  "steer_chat",
]);

export const RunInputStatusSchema = withUnknown([
  "pending",
  "delivered",
  "failed",
  "uncertain",
  "fallback_queued",
  "superseded",
]);

export const RunInputSchema = z.object({
  id: z.string(),
  workspace_id: z.string().optional(),
  run_id: z.string(),
  kind: RunInputKindSchema,
  source_comment_id: z.string().nullish(),
  source_chat_message_id: z.string().nullish(),
  author_type: withUnknown(["member", "agent", "squad"]),
  author_id: z.string(),
  body: z.string(),
  status: RunInputStatusSchema,
  failure_reason: z.string().default(""),
  fallback_run_id: z.string().nullish(),
  delivered_at: timestamp.nullish(),
  created_at: timestamp,
  updated_at: timestamp.optional(),
}).transform(row => ({
  id: row.id,
  ...(row.workspace_id === undefined ? {} : { workspaceId: row.workspace_id }),
  runId: row.run_id,
  kind: row.kind,
  sourceCommentId: row.source_comment_id ?? null,
  sourceChatMessageId: row.source_chat_message_id ?? null,
  authorType: row.author_type,
  authorId: row.author_id,
  body: row.body,
  status: row.status,
  failureReason: row.failure_reason,
  fallbackRunId: row.fallback_run_id ?? null,
  deliveredAt: row.delivered_at ?? null,
  createdAt: row.created_at,
  ...(row.updated_at === undefined ? {} : { updatedAt: row.updated_at }),
}));

export const RunInputListSchema = z.object({
  inputs: z.array(RunInputSchema),
});

export const FallbackRunInputResultSchema = z.object({
  input: RunInputSchema,
  run: RunSummarySchema,
});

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
export type RunScope = z.infer<typeof RunScopeSchema>;
export type RunMode = z.infer<typeof RunModeSchema>;
export type Run = z.infer<typeof RunSchema>;
export type RunSummary = z.infer<typeof RunSummarySchema>;
export type RunInputKind = z.infer<typeof RunInputKindSchema>;
export type RunInputStatus = z.infer<typeof RunInputStatusSchema>;
export type RunInput = z.infer<typeof RunInputSchema>;
export type RunInputList = z.infer<typeof RunInputListSchema>;
export type FallbackRunInputResult = z.infer<typeof FallbackRunInputResultSchema>;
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
