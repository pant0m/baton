import { z } from "zod";
import type { ActorKey } from "../actors";
import { AttachmentSchema } from "../attachments/schema";
import { LabelSummarySchema } from "../labels/schema";
import { RunWaitReasonSchema } from "../runs/schema";
import { actorSchema, date, prioritySchema, timestamp, type ActorInput, type Priority } from "../api/work-fields";

const issueFields = z.object({
  id: z.string(),
  number: z.number().int(),
  identifier: z.string(),
  title: z.string(),
  description: z.string(),
  status_key: z.string(),
  priority: prioritySchema,
  assignee: actorSchema.nullable(),
  creator: actorSchema,
  project_id: z.string().nullable(),
  parent_id: z.string().nullable(),
  start_date: date,
  due_date: date,
  position: z.number(),
  revision: z.number().int(),
  created_at: timestamp,
  updated_at: timestamp,
  sub_issue_count: z.number().int(),
  sub_issue_done_count: z.number().int(),
  waiting_count: z.number().int().nonnegative().default(0),
  start_deferred: z.boolean().default(false),
  has_cancelled_blocker: z.boolean().default(false),
  has_pending_wakeup: z.boolean().optional(),
  labels: z.array(LabelSummarySchema).default([]),
  issue_type_key: z.string().nullish(),
  custom_fields: z.record(z.string(), z.string()).nullish(),
  owner_id: z.string().nullish(),
  duplicate_of_id: z.string().nullish(),
  duplicate_of_identifier: z.string().nullish(),
  unread: z.boolean().optional(),
  subscribed: z.boolean().optional(),
  subscriber_ids: z.array(z.string()).nullish(),
  on_behalf_of_user_id: z.string().nullish(),
  subscribed_by_agent: z.boolean().optional(),
});

function mapIssue<T extends z.infer<typeof issueFields>>({
  status_key, project_id, parent_id, start_date, due_date, created_at, updated_at,
  sub_issue_count, sub_issue_done_count, waiting_count, has_cancelled_blocker, has_pending_wakeup, start_deferred,
  issue_type_key, custom_fields, owner_id,
  duplicate_of_id, duplicate_of_identifier, unread, subscribed, subscriber_ids, on_behalf_of_user_id, subscribed_by_agent,
  ...issue
}: T) {
  return {
    ...issue,
    ...(issue_type_key ? { issueTypeKey: issue_type_key } : {}),
    ...(custom_fields && Object.keys(custom_fields).length > 0 ? { customFields: custom_fields } : {}),
    ...(owner_id ? { ownerId: owner_id } : {}),
    duplicateOfId: duplicate_of_id ?? null,
    duplicateOfIdentifier: duplicate_of_identifier ?? null,
    unread: unread ?? false,
    subscribed: subscribed ?? false,
    subscriberIds: subscriber_ids ?? [],
    ...(on_behalf_of_user_id && { onBehalfOfUserId: on_behalf_of_user_id }),
    ...(subscribed_by_agent && { subscribedByAgent: subscribed_by_agent }),
    statusKey: status_key, projectId: project_id, parentId: parent_id, startDate: start_date, dueDate: due_date,
    waitingCount: waiting_count, hasCancelledBlocker: has_cancelled_blocker, startDeferred: start_deferred,
    ...(has_pending_wakeup === undefined ? {} : { hasPendingWakeup: has_pending_wakeup }),
    createdAt: created_at, updatedAt: updated_at, subIssueCount: sub_issue_count, subIssueDoneCount: sub_issue_done_count,
  };
}

export const IssueSchema = issueFields.transform(mapIssue);
export const IssueDetailSchema = issueFields.extend({ wait_reason: RunWaitReasonSchema.nullish(), acceptance_criteria: z.string().optional(), attachments: z.array(AttachmentSchema).default([]) })
  .transform(({ acceptance_criteria, wait_reason, ...row }) => ({
    ...mapIssue(row),
    ...(acceptance_criteria ? { acceptanceCriteria: acceptance_criteria } : {}),
    ...(wait_reason ? { waitReason: wait_reason } : {}),
  }));
export const MovedIssueSchema = issueFields.extend({ rebalanced: z.boolean() }).transform(mapIssue);
export const IssueChildrenSchema = z.object({ issues: z.array(IssueSchema) });
export const IssueListSchema = IssueChildrenSchema.extend({ next_cursor: z.string().nullable() })
  .transform(({ issues, next_cursor }) => ({ issues, nextCursor: next_cursor }));

export type Issue = z.infer<typeof IssueSchema>;
export type IssueDetail = z.infer<typeof IssueDetailSchema>;
export type MovedIssue = z.infer<typeof MovedIssueSchema>;
export type IssueList = z.infer<typeof IssueListSchema>;
export type IssueChildren = z.infer<typeof IssueChildrenSchema> & { truncated: boolean };

type IssueFields = {
  acceptanceCriteria?: string;
  issueTypeKey?: string;
  customFields?: Readonly<Record<string, string>> | null;
  ownerId?: string | null;
  statusKey?: string;
  priority?: Exclude<Priority, "unknown">;
  assignee?: ActorInput | null;
  projectId?: string | null;
  parentId?: string | null;
  startDate?: string | null;
  dueDate?: string | null;
  labelIds?: readonly string[];
};
export type CreateIssueInput = IssueFields & { title: string; description?: string; dependsOn?: readonly string[] };
export type ReviewDeliveryInput = { reviewSummary?: string; reviewCommentId?: string };
export type UpdateIssueInput = IssueFields & ReviewDeliveryInput & { deferStart?: boolean } & (
  | ({ revision: number } & (
    | { title: string; description?: string; descriptionAttachmentIds?: readonly string[] }
    | { title?: string; description: string; descriptionAttachmentIds?: readonly string[] }
    | { title?: string; description?: string; descriptionAttachmentIds: readonly string[] }
  ))
  | { title?: undefined; description?: undefined; descriptionAttachmentIds?: undefined; revision?: number }
);
/** Anchors come from the visible column and may be nonadjacent on the server. With both anchors, the server places the card directly below beforeId. */
export type MoveIssueInput = { statusKey: string; beforeId: string | null; afterId: string | null; deferStart?: boolean } & ReviewDeliveryInput;
export const ISSUE_DATE_WINDOWS = ["24h", "7d", "30d", "90d"] as const;
export const IssueDateWindowSchema = z.enum(ISSUE_DATE_WINDOWS);
export type IssueDateWindow = z.infer<typeof IssueDateWindowSchema>;

const DATE_WINDOW_MS: Record<IssueDateWindow, number> = {
  "24h": 24 * 60 * 60 * 1000,
  "7d": 7 * 24 * 60 * 60 * 1000,
  "30d": 30 * 24 * 60 * 60 * 1000,
  "90d": 90 * 24 * 60 * 60 * 1000,
};

export function issueDateWindowMs(window: IssueDateWindow): number {
  return DATE_WINDOW_MS[window];
}

export type IssueListFilters = {
  projectId?: string;
  statusKey?: string | readonly string[];
  assignee?: "none" | ActorKey;
  priority?: Exclude<Priority, "unknown">;
  labelId?: string;
  typeKey?: string;
  creator?: ActorKey<"member" | "agent">;
  parentId?: string;
  createdWindow?: IssueDateWindow;
  updatedWindow?: IssueDateWindow;
  createdAfter?: string;
  updatedAfter?: string;
  q?: string;
  limit?: number;
} & (
  | { sort: "position"; order?: never }
  | { sort?: undefined; order?: never }
  | { sort: "updated" | "created" | "priority" | "number"; order?: "asc" | "desc" }
);
export type ListIssuesInput = IssueListFilters & { cursor?: string };

export function issueBody(input: CreateIssueInput | UpdateIssueInput) {
  return {
    acceptance_criteria: input.acceptanceCriteria,
    issue_type_key: input.issueTypeKey,
    custom_fields: input.customFields,
    owner_id: input.ownerId,
    ...("dependsOn" in input && { depends_on: input.dependsOn }),
    ...("reviewSummary" in input && { review_summary: input.reviewSummary }),
    ...("reviewCommentId" in input && { review_comment_id: input.reviewCommentId }),
    ...("deferStart" in input && { defer_start: input.deferStart }),
    title: input.title, description: input.description, status_key: input.statusKey, priority: input.priority,
    assignee: input.assignee, project_id: input.projectId, parent_id: input.parentId,
    start_date: input.startDate, due_date: input.dueDate, label_ids: input.labelIds,
  };
}

export function normalizeIssueFilters({
  statusKey, sort, limit, projectId, assignee, priority, labelId, typeKey, creator, parentId,
  createdWindow, updatedWindow, createdAfter, updatedAfter, q, order,
}: IssueListFilters) {
  const filters = {
    projectId, assignee, priority, labelId, typeKey, creator, parentId,
    createdWindow, updatedWindow, createdAfter, updatedAfter, q, order,
    statusKey: [...new Set(typeof statusKey === "string" ? [statusKey] : statusKey)].sort(),
    sort: sort === "position" ? undefined : sort,
    limit: limit === 50 ? undefined : limit,
  };
  for (const key of Object.keys(filters) as (keyof typeof filters)[]) {
    if (filters[key] === undefined) delete filters[key];
  }
  return filters;
}

export function issueListParams({ cursor, ...input }: ListIssuesInput) {
  const filters = normalizeIssueFilters(input);
  const query = new URLSearchParams();
  if (filters.projectId !== undefined) query.set("project_id", filters.projectId);
  for (const key of filters.statusKey) query.append("status_key", key);
  if (filters.assignee !== undefined) query.set("assignee", filters.assignee);
  if (filters.priority !== undefined) query.set("priority", filters.priority);
  if (filters.labelId !== undefined) query.set("label_id", filters.labelId);
  if (filters.typeKey !== undefined) query.set("type_key", filters.typeKey);
  if (filters.creator !== undefined) query.set("creator", filters.creator);
  if (filters.parentId !== undefined) query.set("parent_id", filters.parentId);
  if (filters.createdWindow !== undefined) query.set("created_window", filters.createdWindow);
  if (filters.updatedWindow !== undefined) query.set("updated_window", filters.updatedWindow);
  if (filters.createdAfter !== undefined) query.set("created_after", filters.createdAfter);
  if (filters.updatedAfter !== undefined) query.set("updated_after", filters.updatedAfter);
  if (filters.q !== undefined) query.set("q", filters.q);
  if (filters.sort !== undefined) query.set("sort", filters.sort);
  if (filters.order !== undefined) query.set("order", filters.order);
  if (filters.limit !== undefined) query.set("limit", String(filters.limit));
  if (cursor !== undefined) query.set("cursor", cursor);
  return query;
}

export function issueListPath(input: ListIssuesInput) {
  const query = issueListParams(input);
  return query.size ? `/api/issues?${query}` : "/api/issues";
}

export const BatchSkippedIssueSchema = z.object({
  id: z.string(),
  identifier: z.string(),
  reason: z.string(),
});
export type BatchSkippedIssue = z.infer<typeof BatchSkippedIssueSchema>;

export const BatchIssuesResultSchema = z.object({
  updated_ids: z.array(z.string()).nullish().transform(ids => ids ?? []),
  deleted_ids: z.array(z.string()).nullish().transform(ids => ids ?? []),
  skipped: z.array(BatchSkippedIssueSchema).nullish().transform(items => items ?? []),
}).transform(({ updated_ids, deleted_ids, skipped }) => ({
  updatedIds: updated_ids,
  deletedIds: deleted_ids,
  skipped,
}));
export type BatchIssuesResult = z.infer<typeof BatchIssuesResultSchema>;

export type BatchIssuesInput = {
  issueIds: readonly string[];
  action: "update" | "delete";
  statusKey?: string;
  deferStart?: boolean;
  priority?: Exclude<Priority, "unknown">;
  assigneeType?: "member" | "agent" | "squad";
  assigneeId?: string | null;
  clearAssignee?: boolean;
  ownerId?: string | null;
  clearOwner?: boolean;
  projectId?: string | null;
  clearProject?: boolean;
  addLabelIds?: readonly string[];
};

export function batchIssuesBody(input: BatchIssuesInput) {
  return {
    issue_ids: [...input.issueIds],
    action: input.action,
    ...(input.statusKey !== undefined ? { status_key: input.statusKey } : {}),
    ...(input.deferStart !== undefined ? { defer_start: input.deferStart } : {}),
    ...(input.priority !== undefined ? { priority: input.priority } : {}),
    ...(input.assigneeType !== undefined ? { assignee_type: input.assigneeType } : {}),
    ...(input.assigneeId !== undefined ? { assignee_id: input.assigneeId } : {}),
    ...(input.clearAssignee !== undefined ? { clear_assignee: input.clearAssignee } : {}),
    ...(input.ownerId !== undefined ? { owner_id: input.ownerId } : {}),
    ...(input.clearOwner !== undefined ? { clear_owner: input.clearOwner } : {}),
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
    ...(input.clearProject !== undefined ? { clear_project: input.clearProject } : {}),
    ...(input.addLabelIds !== undefined ? { add_label_ids: [...input.addLabelIds] } : {}),
  };
}

export const IssueSubscriptionResultSchema = z.object({
  subscribed: z.boolean(),
  subscriber_ids: z.array(z.string()).nullish().transform(ids => ids ?? []),
  subscribed_by_agent: z.boolean().optional(),
}).transform(({ subscribed, subscriber_ids, subscribed_by_agent }) => ({
  subscribed,
  subscriberIds: subscriber_ids,
  ...(subscribed_by_agent && { subscribedByAgent: subscribed_by_agent }),
}));
export type IssueSubscriptionResult = z.infer<typeof IssueSubscriptionResultSchema>;

export interface DelegateIssueCreationInput {
  agentId: string;
  projectId?: string;
  prompt: string;
}

export const DelegatedIssueCreationSchema = z.object({
  chat_id: z.string(),
  run_id: z.string(),
}).transform(({ chat_id, run_id }) => ({ chatId: chat_id, runId: run_id }));
export type DelegatedIssueCreation = z.infer<typeof DelegatedIssueCreationSchema>;

export const IssueReadResultSchema = z.object({
  issue_id: z.string(),
  last_read_at: z.string(),
}).transform(({ issue_id, last_read_at }) => ({
  issueId: issue_id,
  lastReadAt: last_read_at,
}));
export type IssueReadResult = z.infer<typeof IssueReadResultSchema>;
