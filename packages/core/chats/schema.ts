import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";
import { RunInputSchema, RunSchema, RunStatusSchema } from "../runs/schema";

export const PendingDraftRecoverySchema = z.object({
  run_id: z.string(),
  body: z.string(),
}).transform(({ run_id, body }) => ({
  runId: run_id,
  body,
}));

export const ChatVisibilitySchema = z.enum(["private", "workspace"]).optional().catch("private")
  .transform(value => value ?? "private");

export const ChatSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  owner_user_id: z.string(),
  agent_id: z.string(),
  title: z.string(),
  visibility: ChatVisibilitySchema,
  auto_mode: z.boolean().optional().default(false),
  next_turn_seq: z.number().int().nonnegative().default(0),
  pending_draft_recovery: PendingDraftRecoverySchema.nullish(),
  archived_at: timestamp.nullish(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(row => ({
  id: row.id,
  workspaceId: row.workspace_id,
  ownerUserId: row.owner_user_id,
  agentId: row.agent_id,
  title: row.title,
  visibility: row.visibility,
  autoMode: row.auto_mode,
  nextTurnSeq: row.next_turn_seq,
  pendingDraftRecovery: row.pending_draft_recovery ?? null,
  archivedAt: row.archived_at ?? null,
  createdAt: row.created_at,
  updatedAt: row.updated_at,
}));

export const ChatEnvelopeSchema = z.object({
  chat: ChatSchema,
}).transform(({ chat }) => chat);

export const ChatMessageRoleSchema = withUnknown(["user", "assistant"]);
export const ChatMessageAuthorTypeSchema = withUnknown(["member", "agent"]);
export const ChatMessageStatusSchema = withUnknown(["committed", "cancelled", "failed"]);

export const ChatMessageSchema = z.object({
  id: z.string(),
  workspace_id: z.string().optional(),
  chat_id: z.string(),
  turn_seq: z.number().int().nonnegative(),
  role: ChatMessageRoleSchema,
  author_type: ChatMessageAuthorTypeSchema,
  author_id: z.string(),
  body: z.string(),
  run_id: z.string().nullish(),
  steered_run_id: z.string().nullish(),
  published_issue_id: z.string().nullish(),
  status: ChatMessageStatusSchema.optional().transform(status => status ?? "committed"),
  created_at: timestamp,
  updated_at: timestamp.optional(),
}).transform(row => ({
  id: row.id,
  ...(row.workspace_id === undefined ? {} : { workspaceId: row.workspace_id }),
  chatId: row.chat_id,
  turnSeq: row.turn_seq,
  role: row.role,
  authorType: row.author_type,
  authorId: row.author_id,
  body: row.body,
  runId: row.run_id ?? null,
  steeredRunId: row.steered_run_id ?? null,
  ...(row.published_issue_id ? { publishedIssueId: row.published_issue_id } : {}),
  status: row.status,
  createdAt: row.created_at,
  updatedAt: row.updated_at ?? row.created_at,
}));

export const ChatListPageSchema = z.object({
  chats: z.array(ChatSchema),
  next_cursor: z.string().nullish(),
}).transform(({ chats, next_cursor }) => ({
  chats,
  nextCursor: next_cursor ?? null,
}));

export const ChatRunSummarySchema = z.object({
  id: z.string(),
  status: RunStatusSchema,
  trigger_kind: z.string().optional().default("chat"),
  created_at: timestamp,
  started_at: timestamp.nullish(),
  finished_at: timestamp.nullish(),
  duration_ms: z.number().int().nonnegative().nullish(),
  total_tokens: z.number().int().nonnegative().optional().default(0),
  cost_usd: z.number().nullish(),
  tool_count: z.number().int().nonnegative().optional().default(0),
}).transform(row => ({
  id: row.id,
  status: row.status,
  triggerKind: row.trigger_kind,
  createdAt: row.created_at,
  startedAt: row.started_at ?? null,
  finishedAt: row.finished_at ?? null,
  durationMs: row.duration_ms ?? null,
  totalTokens: row.total_tokens,
  costUsd: row.cost_usd ?? null,
  toolCount: row.tool_count,
}));

export const ChatDetailSchema = z.object({
  chat: ChatSchema,
  messages: z.array(ChatMessageSchema).nullish().transform(items => items ?? []),
  active_run: RunSchema.nullish(),
  queued_runs: z.array(RunSchema).nullish().transform(items => items ?? []),
  run_summaries: z.array(ChatRunSummarySchema).nullish().transform(items => items ?? []),
  pending_draft_recovery: PendingDraftRecoverySchema.nullish(),
  next_before_turn_seq: z.number().int().positive().nullish(),
}).transform(row => ({
  chat: row.chat,
  messages: row.messages,
  activeRun: row.active_run ?? null,
  queuedRuns: row.queued_runs,
  runSummaries: row.run_summaries,
  pendingDraftRecovery: row.pending_draft_recovery ?? null,
  ...(row.next_before_turn_seq === undefined ? {} : { nextBeforeTurnSeq: row.next_before_turn_seq }),
}));

export const SendChatMessageResponseSchema = z.object({
  message: ChatMessageSchema,
  run: RunSchema.nullish(),
  run_input: RunInputSchema.nullish(),
}).transform(row => ({
  message: row.message,
  run: row.run ?? null,
  runInput: row.run_input ?? null,
}));

export const StopChatRunResponseSchema = z.object({
  run: RunSchema,
  restored_draft: z.string().nullish(),
}).transform(row => ({
  run: row.run,
  restoredDraft: row.restored_draft ?? null,
}));

export type ChatVisibility = z.infer<typeof ChatVisibilitySchema>;
export type ChatVisibilityFilter = "all" | ChatVisibility;
export type PendingDraftRecovery = z.infer<typeof PendingDraftRecoverySchema>;
export type Chat = z.infer<typeof ChatSchema>;
export type ChatMessageRole = z.infer<typeof ChatMessageRoleSchema>;
export type ChatMessageAuthorType = z.infer<typeof ChatMessageAuthorTypeSchema>;
export type ChatMessageStatus = z.infer<typeof ChatMessageStatusSchema>;
export type ChatMessage = z.infer<typeof ChatMessageSchema>;
export type ChatListPage = z.infer<typeof ChatListPageSchema>;
export type ChatRunSummary = z.infer<typeof ChatRunSummarySchema>;
export type ChatDetail = z.infer<typeof ChatDetailSchema>;
export type SendChatMessageResponse = z.infer<typeof SendChatMessageResponseSchema>;
export type StopChatRunResponse = z.infer<typeof StopChatRunResponseSchema>;

export interface ListChatsInput {
  includeArchived?: boolean;
  visibility?: ChatVisibilityFilter;
  limit?: number;
  cursor?: string;
}

export interface CreateChatInput {
  agent_id: string;
  title?: string;
  visibility?: ChatVisibility;
  auto_mode?: boolean;
}

export interface GetChatInput {
  limit?: number;
  beforeTurnSeq?: number;
}

export interface UpdateChatInput {
  title?: string;
  visibility?: ChatVisibility;
  auto_mode?: boolean;
}

export type ChatBusyAction = "steer" | "queue";

export interface SendChatMessageInput {
  body: string;
  client_op_id?: string;
  busy_action?: ChatBusyAction;
  target_run_id?: string;
  skill_slug?: string;
  context_project_id?: string;
}

export function normalizeChatListFilters({ includeArchived, visibility, limit, cursor }: ListChatsInput = {}) {
  return {
    includeArchived: includeArchived ?? false,
    ...(visibility && visibility !== "all" ? { visibility } : {}),
    ...(limit === undefined ? {} : { limit }),
    ...(cursor === undefined ? {} : { cursor }),
  };
}
