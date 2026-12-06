import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const MessageDraftSchema = z.object({
  id: z.string(),
  provider: z.string(),
  title: z.string(),
  description: z.string().nullish().transform(value => value ?? ""),
  status: z.enum(["pending", "created", "discarded", "expired", "unknown"]).catch("unknown"),
  issue_id: z.string().nullish(),
  issue_identifier: z.string().nullish(),
  issue_title: z.string().nullish(),
  expires_at: timestamp,
}).transform(({ issue_id, issue_identifier, issue_title, expires_at, ...draft }) => ({
  ...draft, issueId: issue_id ?? null, issueIdentifier: issue_identifier ?? "", issueTitle: issue_title ?? "", expiresAt: expires_at,
}));

export const MessagingBindingsSchema = z.object({
  bindings: z.array(z.object({
    id: z.string(), provider: z.string(), sender_id: z.string(), agent_id: z.string(), agent_name: z.string(),
    created_at: timestamp.nullish(),
    agent_available: z.boolean().nullish(),
  }).transform(({ sender_id, agent_id, agent_name, created_at, agent_available, ...binding }) => ({
    ...binding, senderId: sender_id, agentId: agent_id, agentName: agent_name,
    createdAt: created_at ?? null, agentAvailable: agent_available ?? true,
  }))).default([]),
});

export const MessagingBindingPreviewSchema = z.object({
  provider: z.string(),
  sender_id: z.string(),
  agent_id: z.string().nullish(),
  agent_name: z.string().nullish(),
  state: z.enum(["ready", "bound", "forbidden", "unknown"]).catch("unknown"),
}).transform(({ sender_id, agent_id, agent_name, ...preview }) => ({
  ...preview, senderId: sender_id, agentId: agent_id ?? null, agentName: agent_name ?? "",
}));

export type MessageDraft = z.infer<typeof MessageDraftSchema>;
export type MessagingBindings = z.infer<typeof MessagingBindingsSchema>;
export type MessagingBindingPreview = z.infer<typeof MessagingBindingPreviewSchema>;
