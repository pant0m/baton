import { z } from "zod";
import { actorSchema, timestamp, withUnknown } from "../api/work-fields";
import { AttachmentSchema } from "../attachments/schema";
import { RunInputSchema, RunSummarySchema, type RunInput, type RunSummary } from "../runs/schema";

const mentionSchema = z.object({ type: withUnknown(["member", "agent", "squad", "issue"]), id: z.string() });

export const CommentSchema = z.object({
  id: z.string(),
  issue_id: z.string(),
  root_id: z.string().nullable(),
  reply_to_id: z.string().nullable(),
  author: actorSchema,
  body: z.string(),
  is_note: z.boolean(),
  mentions: z.array(mentionSchema),
  revision: z.number().int(),
  deleted: z.boolean(),
  created_at: timestamp,
  updated_at: timestamp,
  attachments: z.array(AttachmentSchema).default([]),
}).transform(({ issue_id, root_id, reply_to_id, is_note, created_at, updated_at, ...comment }) => ({
  ...comment, issueId: issue_id, rootId: root_id, replyToId: reply_to_id, isNote: is_note,
  createdAt: created_at, updatedAt: updated_at,
}));

export const CommentListSchema = z.object({ comments: z.array(CommentSchema) });
export type Comment = z.infer<typeof CommentSchema>;
export type CommentList = z.infer<typeof CommentListSchema> & { truncated: boolean };

export interface CreateCommentResponse {
  comment: Comment;
  triggeredRuns: RunSummary[];
  runInputs: RunInput[];
}

const createCommentEnvelopeSchema = z.object({
  comment: CommentSchema,
  triggered_runs: z.array(RunSummarySchema).nullish().transform(items => items ?? []),
  run_inputs: z.array(RunInputSchema).nullish().transform(items => items ?? []),
}).transform(({ comment, triggered_runs, run_inputs }): CreateCommentResponse => ({
  comment,
  triggeredRuns: triggered_runs,
  runInputs: run_inputs,
}));

export const CreateCommentResponseSchema: z.ZodType<CreateCommentResponse> = z.union([
  createCommentEnvelopeSchema,
  CommentSchema.transform((comment): CreateCommentResponse => ({
    comment,
    triggeredRuns: [],
    runInputs: [],
  })),
]);

export type BusyActionChoice = "steer" | "queue" | "restart" | "ignore";
export type BusyActionInput = {
  action: BusyActionChoice;
  target_run_id?: string;
};
export type CreateCommentInput = {
  body: string;
  replyToId?: string;
  attachmentIds?: readonly string[];
  client_op_id?: string;
  busy_actions?: Readonly<Record<string, BusyActionInput>>;
};
export type UpdateCommentInput = { body: string; revision: number };
