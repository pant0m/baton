import { z } from "zod";
import { timestamp } from "../api/work-fields";

export const InboxTabSchema = z.enum(["inbox", "snoozed", "archived"]);
export type InboxTab = z.infer<typeof InboxTabSchema>;

export const InboxItemSchema = z.object({
  id: z.string(),
  workspace_id: z.string(),
  user_id: z.string(),
  issue_id: z.string().nullish().transform((value) => value ?? null),
  issue_identifier: z.string().nullish().transform((value) => value ?? ""),
  issue_title: z.string().nullish().transform((value) => value ?? ""),
  kind: z.string(),
  details: z.object({doc_id: z.string().optional(), root_id: z.string().optional(), reply_notice: z.string().optional()}).nullish(),
  title: z.string().nullish().transform((value) => value ?? ""),
  body: z.string().nullish().transform((value) => value ?? ""),
  actor_type: z.string().nullish().transform((value) => value ?? ""),
  actor_id: z.string().nullish().transform((value) => value ?? ""),
  actor_name: z.string().nullish().transform((value) => value ?? ""),
  read_at: timestamp.nullish().transform((value) => value ?? null),
  archived_at: timestamp.nullish().transform((value) => value ?? null),
  snoozed_until: timestamp.nullish().transform((value) => value ?? null),
  returned_at: timestamp.nullish().transform((value) => value ?? null),
  created_at: timestamp,
}).transform(({
  workspace_id,
  user_id,
  issue_id,
  issue_identifier,
  issue_title,
  actor_type,
  actor_id,
  actor_name,
  read_at,
  archived_at,
  snoozed_until,
  returned_at,
  created_at,
  ...item
}) => ({
  ...item,
  workspaceId: workspace_id,
  userId: user_id,
  issueId: issue_id,
  issueIdentifier: issue_identifier,
  issueTitle: issue_title,
  actorType: actor_type,
  actorId: actor_id,
  actorName: actor_name,
  readAt: read_at,
  archivedAt: archived_at,
  snoozedUntil: snoozed_until,
  returnedAt: returned_at,
  createdAt: created_at,
}));

export const InboxListSchema = z.object({
  items: z.array(InboxItemSchema).nullish().transform((items) => items ?? []),
  unread_count: z.number().int().nonnegative().optional().default(0),
}).transform(({ items, unread_count }) => ({
  items,
  unreadCount: unread_count,
}));

export type InboxItem = z.infer<typeof InboxItemSchema>;
export type InboxList = z.infer<typeof InboxListSchema>;

export interface SnoozeInboxItemInput {
  id: string;
  snoozedUntil: string;
}
