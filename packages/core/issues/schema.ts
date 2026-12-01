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
  has_cancelled_blocker: z.boolean().default(false),
  labels: z.array(LabelSummarySchema).default([]),
  issue_type_key: z.string().nullish(),
  custom_fields: z.record(z.string(), z.string()).nullish(),
  owner_id: z.string().nullish(),
});

function mapIssue<T extends z.infer<typeof issueFields>>({
  status_key, project_id, parent_id, start_date, due_date, created_at, updated_at,
  sub_issue_count, sub_issue_done_count, waiting_count, has_cancelled_blocker,
  issue_type_key, custom_fields, owner_id, ...issue
}: T) {
  return {
    ...issue,
    ...(issue_type_key ? { issueTypeKey: issue_type_key } : {}),
    ...(custom_fields && Object.keys(custom_fields).length > 0 ? { customFields: custom_fields } : {}),
    ...(owner_id ? { ownerId: owner_id } : {}),
    statusKey: status_key, projectId: project_id, parentId: parent_id, startDate: start_date, dueDate: due_date,
    waitingCount: waiting_count, hasCancelledBlocker: has_cancelled_blocker,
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
export type UpdateIssueInput = IssueFields & ReviewDeliveryInput & (
  | ({ revision: number } & (
    | { title: string; description?: string; descriptionAttachmentIds?: readonly string[] }
    | { title?: string; description: string; descriptionAttachmentIds?: readonly string[] }
    | { title?: string; description?: string; descriptionAttachmentIds: readonly string[] }
  ))
  | { title?: undefined; description?: undefined; descriptionAttachmentIds?: undefined; revision?: number }
);
/** Anchors come from the visible column and may be nonadjacent on the server. With both anchors, the server places the card directly below beforeId. */
export type MoveIssueInput = { statusKey: string; beforeId: string | null; afterId: string | null } & ReviewDeliveryInput;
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
