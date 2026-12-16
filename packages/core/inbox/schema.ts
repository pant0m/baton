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
  details: z.object({
    draft_id: z.string().optional(),
    draft_status: z.string().optional(),
    app_id: z.string().optional(),
    doc_id: z.string().optional(),
    root_id: z.string().optional(),
    comment_id: z.string().optional(),
    reply_notice: z.string().optional(),
    run_id: z.string().optional(),
    project_id: z.string().optional(),
    project_name: z.string().optional(),
    from: z.string().optional(),
    to: z.string().optional(),
    reason: z.string().optional(),
  }).nullish(),
  title: z.string().nullish().transform((value) => value ?? ""),
  body: z.string().nullish().transform((value) => value ?? ""),
  actor_type: z.string().nullish().transform((value) => value ?? ""),
  actor_id: z.string().nullish().transform((value) => value ?? ""),
  actor_name: z.string().nullish().transform((value) => value ?? ""),
  on_behalf_of_user_id: z.string().nullish(),
  creation_agent_name: z.string().nullish(),
  creation_requester_name: z.string().nullish(),
  subscribed_by_agent: z.boolean().optional(),
  subscribed: z.boolean().optional(),
  read_at: timestamp.nullish().transform((value) => value ?? null),
  archived_at: timestamp.nullish().transform((value) => value ?? null),
  snoozed_until: timestamp.nullish().transform((value) => value ?? null),
  returned_at: timestamp.nullish().transform((value) => value ?? null),
  created_at: timestamp,
  // A row stands for the member's notifications on one issue; older servers send one notification per row.
  items_count: z.number().int().positive().nullish(),
  unread: z.boolean().nullish(),
  snooze_arrivals: z.number().int().nonnegative().nullish(),
  issue_status_key: z.string().nullish(),
  assigned_to_me: z.boolean().nullish(),
}).transform(({
  workspace_id,
  user_id,
  issue_id,
  issue_identifier,
  issue_title,
  actor_type,
  actor_id,
  actor_name,
  on_behalf_of_user_id,
  creation_agent_name,
  creation_requester_name,
  subscribed_by_agent,
  subscribed,
  read_at,
  archived_at,
  snoozed_until,
  returned_at,
  created_at,
  items_count,
  unread,
  snooze_arrivals,
  issue_status_key,
  assigned_to_me,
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
  ...(on_behalf_of_user_id && { onBehalfOfUserId: on_behalf_of_user_id }),
  ...(creation_agent_name && { creationAgentName: creation_agent_name }),
  ...(creation_requester_name && { creationRequesterName: creation_requester_name }),
  ...(subscribed_by_agent && { subscribedByAgent: subscribed_by_agent }),
  ...(subscribed && { subscribed }),
  readAt: read_at,
  archivedAt: archived_at,
  snoozedUntil: snoozed_until,
  returnedAt: returned_at,
  createdAt: created_at,
  itemsCount: items_count ?? 1,
  unread: unread ?? !read_at,
  snoozeArrivals: snooze_arrivals ?? 0,
  issueStatusKey: issue_status_key ?? "",
  assignedToMe: assigned_to_me ?? false,
}));

const unreadCount = z.number().int().nonnegative().optional().default(0);

export const InboxCountSchema = z.object({
  unread_count: unreadCount,
  next_snooze_wake_at: timestamp.nullish(),
}).transform(row => ({ unreadCount: row.unread_count, nextSnoozeWakeAt: row.next_snooze_wake_at ?? null }));

export type InboxCount = z.infer<typeof InboxCountSchema>;

export const InboxListSchema = z.object({
  items: z.array(InboxItemSchema).nullish().transform((items) => items ?? []),
  unread_count: unreadCount,
}).transform(({ items, unread_count }) => ({
  items,
  unreadCount: unread_count,
}));

export const InboxArchiveAllResultSchema = z.object({
  archived: z.number().int().nonnegative().optional().default(0),
});
export type InboxArchiveAllResult = z.infer<typeof InboxArchiveAllResultSchema>;

export type InboxItem = z.infer<typeof InboxItemSchema>;
export type InboxList = z.infer<typeof InboxListSchema>;

export interface SnoozeInboxItemInput {
  id: string;
  snoozedUntil: string;
}

export const IssueSnoozeResultSchema = z.object({
  issue_id: z.string(),
  snoozed_until: timestamp.nullish().transform((value) => value ?? null),
  changed: z.number().int().nonnegative().optional().default(0),
}).transform(({ issue_id, snoozed_until, changed }) => ({
  issueId: issue_id,
  snoozedUntil: snoozed_until,
  changed,
}));

export type IssueSnoozeResult = z.infer<typeof IssueSnoozeResultSchema>;

export interface SnoozeIssueInput {
  issueRef: string;
  snoozedUntil: string;
}

export interface ArchiveAllInboxInput {
  tab: Exclude<InboxTab, "archived">;
  ids: string[];
}
