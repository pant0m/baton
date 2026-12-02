import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const PEER_ASK_STATUSES = ["pending", "answered", "failed", "expired", "cancelled"] as const;
export const PeerAskStatusSchema = withUnknown(PEER_ASK_STATUSES);
export type PeerAskStatus = z.infer<typeof PeerAskStatusSchema>;

export const PEER_ASK_RESUME_STATES = ["none", "pending", "enqueued", "skipped"] as const;
export const PeerAskResumeStateSchema = withUnknown(PEER_ASK_RESUME_STATES);
export type PeerAskResumeState = z.infer<typeof PeerAskResumeStateSchema>;

export const PeerAskSchema = z
  .object({
    id: z.string(),
    workspace_id: z.string(),
    issue_id: z.string(),
    asker_agent_id: z.string(),
    asker_run_id: z.string(),
    target_agent_id: z.string(),
    ask_comment_id: z.string(),
    parent_ask_id: z.string().nullish(),
    depth: z.number().int().nullish().transform(value => value ?? 0),
    status: PeerAskStatusSchema,
    resolution: z.string().nullish().transform(value => value ?? ""),
    target_run_id: z.string().nullish(),
    reply_comment_id: z.string().nullish(),
    resume_state: PeerAskResumeStateSchema.nullish().transform(value => value ?? "none"),
    resume_run_id: z.string().nullish(),
    question_body: z.string().nullish().transform(value => value ?? ""),
    reply_body: z.string().nullish().transform(value => value ?? ""),
    auto_reply_body: z.string().nullish(),
    expires_at: timestamp,
    resolved_at: timestamp.nullish(),
    created_at: timestamp,
    updated_at: timestamp,
  })
  .transform(row => ({
    id: row.id,
    workspaceId: row.workspace_id,
    issueId: row.issue_id,
    askerAgentId: row.asker_agent_id,
    askerRunId: row.asker_run_id,
    targetAgentId: row.target_agent_id,
    askCommentId: row.ask_comment_id,
    parentAskId: row.parent_ask_id ?? null,
    depth: row.depth,
    status: row.status,
    resolution: row.resolution,
    targetRunId: row.target_run_id ?? null,
    replyCommentId: row.reply_comment_id ?? null,
    resumeState: row.resume_state,
    resumeRunId: row.resume_run_id ?? null,
    questionBody: row.question_body,
    replyBody: row.reply_body || row.auto_reply_body || "",
    expiresAt: row.expires_at,
    resolvedAt: row.resolved_at ?? null,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  }));

export type PeerAsk = z.infer<typeof PeerAskSchema>;

export const PeerAskListEnvelopeSchema = z.object({
  peer_asks: z.array(PeerAskSchema).nullish().transform(v => v ?? []),
});

export type PeerAskList = z.infer<typeof PeerAskListEnvelopeSchema>;

export const PeerAskEnvelopeSchema = z
  .object({ peer_ask: PeerAskSchema })
  .transform(r => r.peer_ask);

export function parsePeerAskResponse(data: unknown): PeerAsk {
  const envelope = PeerAskEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return PeerAskSchema.parse(data);
}

export interface ReplyPeerAskInput {
  body: string;
}
