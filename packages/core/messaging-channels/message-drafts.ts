import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const MessageDraftSchema = z.object({
  id: z.string(),
  provider: z.string(),
  title: z.string(),
  description: z.string().nullish().transform(value => value ?? ""),
  status: z.enum(["pending", "created", "discarded", "expired", "unknown"]).catch("unknown"),
  issue_id: z.string().nullish(),
  expires_at: timestamp,
}).transform(({ issue_id, expires_at, ...draft }) => ({ ...draft, issueId: issue_id ?? null, expiresAt: expires_at }));

export const MessagingBindingsSchema = z.object({
  bindings: z.array(z.object({
    id: z.string(), provider: z.string(), sender_id: z.string(), agent_id: z.string(), agent_name: z.string(),
  }).transform(({ sender_id, agent_id, agent_name, ...binding }) => ({
    ...binding, senderId: sender_id, agentId: agent_id, agentName: agent_name,
  }))).default([]),
});

export type MessageDraft = z.infer<typeof MessageDraftSchema>;
export type MessagingBindings = z.infer<typeof MessagingBindingsSchema>;
