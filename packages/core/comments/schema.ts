import { z } from "zod";
import { actorSchema, timestamp, withUnknown } from "../api/work-fields";
import { AttachmentSchema } from "../attachments/schema";
import { RunInputSchema, RunSummarySchema, type RunInput, type RunSummary } from "../runs/schema";

const mentionSchema = z.object({ type: withUnknown(["member", "agent", "squad", "issue", "all"]), id: z.string() });

export const CommentReactionSummarySchema = z.object({
  emoji: z.string(),
  count: z.number().int().nonnegative(),
  user_ids: z.array(z.string()).nullish().transform(ids => ids ?? []),
  reacted_by_me: z.boolean().optional().default(false),
}).transform(({ user_ids, reacted_by_me, ...reaction }) => ({
  ...reaction,
  userIds: user_ids,
  reactedByMe: reacted_by_me,
}));
export type CommentReactionSummary = z.infer<typeof CommentReactionSummarySchema>;

export const CommentReactionsResponseSchema = z.object({
  reactions: z.array(CommentReactionSummarySchema).nullish().transform(items => items ?? []),
});
export type CommentReactionsResponse = z.infer<typeof CommentReactionsResponseSchema>;

export const CommentSchema = z.object({
  id: z.string(),
  issue_id: z.string(),
  root_id: z.string().nullable(),
  reply_to_id: z.string().nullable(),
  source_run_id: z.string().nullish(),
  author: actorSchema,
  body: z.string(),
  is_note: z.boolean(),
  mentions: z.array(mentionSchema),
  revision: z.number().int(),
  deleted: z.boolean(),
  created_at: timestamp,
  updated_at: timestamp,
  attachments: z.array(AttachmentSchema).default([]),
  resolved_at: timestamp.nullish().transform(value => value ?? null),
  resolved_by: z.string().nullish().transform(value => value ?? null),
  pinned_at: timestamp.nullish().transform(value => value ?? null),
  pinned_by: actorSchema.nullish().transform(value => value ?? null),
  reactions: z.array(CommentReactionSummarySchema).nullish().transform(items => items ?? []),
  steering: z.array(z.object({
    agent_id: z.string(),
    agent_name: z.string(),
    delivered_at: timestamp.nullish(),
  }).transform(({ agent_id, agent_name, delivered_at }) => ({
    agentId: agent_id, agentName: agent_name, deliveredAt: delivered_at ?? null,
  }))).default([]),
}).transform(({ issue_id, root_id, reply_to_id, source_run_id, is_note, created_at, updated_at, resolved_at, resolved_by, pinned_at, pinned_by, ...comment }) => ({
  ...comment, issueId: issue_id, rootId: root_id, replyToId: reply_to_id, isNote: is_note,
  ...(source_run_id ? { sourceRunId: source_run_id } : {}),
  createdAt: created_at, updatedAt: updated_at, resolvedAt: resolved_at, resolvedBy: resolved_by,
  pinnedAt: pinned_at, pinnedBy: pinned_by,
}));

/** Matches the server's per-issue limit on pinned comments. */
export const COMMENT_PIN_LIMIT = 3;
/** Matches the server's limit on a comment body, counted in Unicode code points. */
export const COMMENT_BODY_MAX_CHARS = 65_536;

export const CommentListSchema = z.object({ comments: z.array(CommentSchema) });
export type Comment = z.infer<typeof CommentSchema>;
export type CommentList = z.infer<typeof CommentListSchema> & { truncated: boolean };

export function pinnedComments(comments: readonly Comment[]): Comment[] {
  return comments.filter(comment => comment.pinnedAt !== null && !comment.deleted);
}

export interface CreateCommentResponse {
  comment: Comment;
  triggeredRuns: RunSummary[];
  runInputs: RunInput[];
}

export const CreateCommentResponseSchema: z.ZodType<CreateCommentResponse> = z.object({
  comment: CommentSchema,
  triggered_runs: z.array(RunSummarySchema),
  run_inputs: z.array(RunInputSchema),
}).transform(({ comment, triggered_runs, run_inputs }): CreateCommentResponse => ({
  comment,
  triggeredRuns: triggered_runs,
  runInputs: run_inputs,
}));

export type BusyActionChoice = "steer" | "queue" | "restart" | "ignore";
export type BusyActionInput = {
  action: BusyActionChoice;
  target_run_id?: string;
};
export type CreateCommentInput = {
  body: string;
  replyToId?: string;
  isNote?: boolean;
  attachmentIds?: readonly string[];
  client_op_id?: string;
  busy_actions?: Readonly<Record<string, BusyActionInput>>;
};
export type UpdateCommentInput = { body: string; revision: number };

export const CommentRoutingPreviewSchema = z.object({
  recipients: z.array(z.object({
    type: withUnknown(["agent", "squad"]),
    id: z.string().uuid(),
    name: z.string(),
    outcome: withUnknown(["start", "busy", "skipped"]),
    reason: z.string(),
  })).default([]),
});

export type CommentRoutingPreview = z.infer<typeof CommentRoutingPreviewSchema>;
