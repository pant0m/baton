import { z } from "zod";
import { AttachmentSchema } from "../attachments/schema";
import { timestamp, withUnknown, type ActorInput, type Priority } from "../api/work-fields";
import { IssueDetailSchema } from "../issues/schema";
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
  doc_thread_id: z.string().nullish(),
  auto_mode: z.boolean().optional().default(false),
  pending_wakeups: z.number().int().nonnegative().default(0),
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
  ...(row.doc_thread_id ? {docThreadId: row.doc_thread_id} : {}),
  autoMode: row.auto_mode,
  pendingWakeups: row.pending_wakeups,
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
export const ChatMessageAuthorTypeSchema = withUnknown(["member", "agent", "autopilot"]);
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
  attachments: z.array(AttachmentSchema).default([]),
  run_id: z.string().nullish(),
  wakeup_id: z.string().nullable().default(null),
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
  attachments: row.attachments,
  runId: row.run_id ?? null,
  wakeupId: row.wakeup_id,
  steeredRunId: row.steered_run_id ?? null,
  ...(row.published_issue_id ? { publishedIssueId: row.published_issue_id } : {}),
  status: row.status,
  createdAt: row.created_at,
  updatedAt: row.updated_at ?? row.created_at,
}));

export const ChatListItemSchema = ChatSchema.and(z.object({
  pinned_at: timestamp.nullish(),
  running: z.boolean().default(false),
  unread: z.boolean().default(false),
}).transform(({ pinned_at, running, unread }) => ({ pinnedAt: pinned_at ?? null, running, unread })));

export const ChatListPageSchema = z.object({
  chats: z.array(ChatListItemSchema),
  next_cursor: z.string().nullish(),
}).transform(({ chats, next_cursor }) => ({
  chats,
  nextCursor: next_cursor ?? null,
}));

export const ChatSummarySchema = z.object({
  unread_count: z.number().int().nonnegative(),
  running_count: z.number().int().nonnegative(),
}).transform(({ unread_count, running_count }) => ({ unreadCount: unread_count, runningCount: running_count }));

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
  transcript_purged_at: timestamp.nullish(),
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
  transcriptPurgedAt: row.transcript_purged_at ?? null,
}));

export const ChatDetailSchema = z.object({
  chat: ChatSchema,
  messages: z.array(ChatMessageSchema).nullish().transform(items => items ?? []),
  active_run: RunSchema.nullish(),
  queued_runs: z.array(RunSchema).nullish().transform(items => items ?? []),
  run_summaries: z.array(ChatRunSummarySchema).nullish().transform(items => items ?? []),
  draft_attachments: z.array(AttachmentSchema).default([]),
  pending_draft_recovery: PendingDraftRecoverySchema.nullish(),
  unread_message_id: z.string().nullish(),
  next_before_turn_seq: z.number().int().positive().nullish(),
}).transform(row => ({
  chat: row.chat,
  messages: row.messages,
  activeRun: row.active_run ?? null,
  queuedRuns: row.queued_runs,
  runSummaries: row.run_summaries,
  draftAttachments: row.draft_attachments,
  pendingDraftRecovery: row.pending_draft_recovery ?? null,
  ...(row.unread_message_id ? { unreadMessageId: row.unread_message_id } : {}),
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
  restored_attachments: z.array(AttachmentSchema).default([]),
}).transform(row => ({
  run: row.run,
  restoredDraft: row.restored_draft ?? null,
  restoredAttachments: row.restored_attachments,
}));

export const SynthesizedSubtaskSchema = z.object({
  title: z.string(),
  description: z.string().nullish().transform(value => value ?? ""),
  depends_on_indices: z.array(z.number().int().nonnegative()).nullish().transform(items => items ?? []),
}).transform(({ depends_on_indices, ...subtask }) => ({
  ...subtask,
  dependsOnIndices: depends_on_indices,
}));

export const SynthesizedChatDraftSchema = z.object({
  title: z.string(),
  description: z.string().nullish().transform(value => value ?? ""),
  acceptance_criteria: z.string().nullish().transform(value => value ?? ""),
  suggested_subtasks: z.array(SynthesizedSubtaskSchema).nullish().transform(items => items ?? []),
  source_message_ids: z.array(z.string()).nullish().transform(items => items ?? []),
}).transform(({ acceptance_criteria, suggested_subtasks, source_message_ids, ...draft }) => ({
  ...draft,
  acceptanceCriteria: acceptance_criteria,
  suggestedSubtasks: suggested_subtasks,
  sourceMessageIds: source_message_ids,
}));

const SynthesizedChatDraftEnvelopeSchema = z.object({
  draft: SynthesizedChatDraftSchema,
}).transform(({ draft }) => draft);

export function parseSynthesizedChatDraftResponse(data: unknown): SynthesizedChatDraft {
  const envelope = SynthesizedChatDraftEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return SynthesizedChatDraftSchema.parse(data);
}

export const PublishedIssueBundleSchema = z.object({
  parent: IssueDetailSchema,
  subtasks: z.array(IssueDetailSchema).nullish().transform(items => items ?? []),
  dependencies_created: z.number().int().nonnegative().optional().default(0),
}).transform(({ parent, subtasks, dependencies_created }) => ({
  parent,
  subtasks,
  dependenciesCreated: dependencies_created,
}));

export const ChatSuggestionSchema = z.object({
  id: z.string(), label: z.string().trim().min(1), prompt: z.string().min(1),
  primary: z.boolean().default(false),
});

export const ChatSuggestionListSchema = z.object({
  message_id: z.string().nullable(),
  suggestions: z.array(ChatSuggestionSchema).nullish().transform(items => items ?? []),
  can_refresh: z.boolean().default(false),
  pending: z.boolean().default(false),
}).transform(({ message_id, suggestions, can_refresh, pending }) => ({
  messageId: message_id, suggestions, canRefresh: can_refresh, pending,
}));

export type ChatVisibility = z.infer<typeof ChatVisibilitySchema>;
export type ChatVisibilityFilter = "all" | ChatVisibility;
export type PendingDraftRecovery = z.infer<typeof PendingDraftRecoverySchema>;
export type Chat = z.infer<typeof ChatSchema>;
export type ChatListItem = z.infer<typeof ChatListItemSchema>;
export type ChatSummary = z.infer<typeof ChatSummarySchema>;
export type ChatMessageRole = z.infer<typeof ChatMessageRoleSchema>;
export type ChatMessageAuthorType = z.infer<typeof ChatMessageAuthorTypeSchema>;
export type ChatMessageStatus = z.infer<typeof ChatMessageStatusSchema>;
export type ChatMessage = z.infer<typeof ChatMessageSchema>;
export type ChatListPage = z.infer<typeof ChatListPageSchema>;
export type ChatRunSummary = z.infer<typeof ChatRunSummarySchema>;
export type ChatDetail = z.infer<typeof ChatDetailSchema>;
export type SendChatMessageResponse = z.infer<typeof SendChatMessageResponseSchema>;
export type StopChatRunResponse = z.infer<typeof StopChatRunResponseSchema>;
export type SynthesizedSubtask = z.infer<typeof SynthesizedSubtaskSchema>;
export type SynthesizedChatDraft = z.infer<typeof SynthesizedChatDraftSchema>;
export type PublishedIssueBundle = z.infer<typeof PublishedIssueBundleSchema>;
export type ChatSuggestion = z.infer<typeof ChatSuggestionSchema>;
export type ChatSuggestionList = z.infer<typeof ChatSuggestionListSchema>;

export const CHAT_PINNED_AGENTS_LIMIT = 8;

export const ChatPinnedAgentSchema = z.object({
  agent_id: z.string(),
  position: z.number().int().nonnegative().optional().default(0),
  created_at: z.string().optional().default(""),
}).transform(row => ({
  agentId: row.agent_id,
  position: row.position,
  createdAt: row.created_at,
}));

export const ChatPinnedAgentListSchema = z.object({
  pinned_agents: z.array(ChatPinnedAgentSchema).optional().default([]),
}).transform(row => ({
  pinnedAgents: row.pinned_agents,
}));

export type ChatPinnedAgent = z.infer<typeof ChatPinnedAgentSchema>;
export type ChatPinnedAgentList = z.infer<typeof ChatPinnedAgentListSchema>;

export interface SynthesizeChatDraftInput {
  messageIds?: readonly string[];
}

export interface PublishChatIssueBundleSubtaskInput {
  title: string;
  description?: string;
  dependsOnIndices?: readonly number[];
}

export interface PublishChatIssueBundleInput {
  sourceMessageId: string;
  title: string;
  description?: string;
  acceptanceCriteria?: string;
  projectId?: string | null;
  priority?: Exclude<Priority, "unknown">;
  assignee?: ActorInput | null;
  assigneeType?: ActorInput["type"] | "";
  assigneeId?: string | null;
  issueTypeKey?: string;
  customFields?: Record<string, string>;
  subtasks?: readonly PublishChatIssueBundleSubtaskInput[];
}

export function synthesizeChatDraftBody(input: SynthesizeChatDraftInput = {}) {
  return {
    ...(input.messageIds !== undefined ? { message_ids: [...input.messageIds] } : {}),
  };
}

export function publishChatIssueBundleBody(input: PublishChatIssueBundleInput) {
  const assigneeType = input.assignee !== undefined
    ? (input.assignee ? input.assignee.type : "")
    : input.assigneeType;
  const assigneeId = input.assignee !== undefined
    ? (input.assignee ? input.assignee.id : null)
    : input.assigneeId;

  return {
    source_message_id: input.sourceMessageId,
    title: input.title,
    ...(input.description !== undefined ? { description: input.description } : {}),
    ...(input.acceptanceCriteria !== undefined ? { acceptance_criteria: input.acceptanceCriteria } : {}),
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
    ...(input.priority !== undefined ? { priority: input.priority } : {}),
    ...(assigneeType !== undefined ? { assignee_type: assigneeType } : {}),
    ...(assigneeId !== undefined ? { assignee_id: assigneeId } : {}),
    ...(input.issueTypeKey !== undefined ? { issue_type_key: input.issueTypeKey } : {}),
    ...(input.customFields !== undefined ? { custom_fields: input.customFields } : {}),
    ...(input.subtasks !== undefined
      ? {
          subtasks: input.subtasks.map((sub) => ({
            title: sub.title,
            ...(sub.description !== undefined ? { description: sub.description } : {}),
            ...(sub.dependsOnIndices !== undefined ? { depends_on_indices: [...sub.dependsOnIndices] } : {}),
          })),
        }
      : {}),
  };
}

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
export type ChatQueuedAction = "edit" | "delete";

export interface SendChatMessageInput {
  body: string;
  attachment_ids?: string[];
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
