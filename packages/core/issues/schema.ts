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
  // Servers before split revisions send only the combined revision.
  title_revision: z.number().int().optional(),
  description_revision: z.number().int().optional(),
  created_at: timestamp,
  updated_at: timestamp,
  sub_issue_count: z.number().int(),
  sub_issue_done_count: z.number().int(),
  waiting_count: z.number().int().nonnegative().default(0),
  start_deferred: z.boolean().default(false),
  self_completed: z.boolean().optional().catch(false),
  has_cancelled_blocker: z.boolean().default(false),
  has_pending_wakeup: z.boolean().optional(),
  labels: z.array(LabelSummarySchema).default([]),
  issue_type_key: z.string().nullish(),
  custom_fields: z.record(z.string(), z.string()).nullish(),
  property_values: z.record(z.string(), z.unknown()).nullish(),
  owner_id: z.string().nullish(),
  duplicate_of_id: z.string().nullish(),
  duplicate_of_identifier: z.string().nullish(),
  unread: z.boolean().optional(),
  subscribed: z.boolean().optional(),
  subscriber_ids: z.array(z.string()).nullish(),
  on_behalf_of_user_id: z.string().nullish(),
  subscribed_by_agent: z.boolean().optional(),
  active_run_status: z.enum(["queued", "claimed", "running"]).optional().catch(undefined),
  active_agent_name: z.string().optional(),
  pr_count: z.number().int().nonnegative().optional(),
  pr_state: z.enum(["open", "draft", "merged", "closed"]).optional().catch(undefined),
});

function mapIssue<T extends z.infer<typeof issueFields>>({
  status_key, project_id, parent_id, start_date, due_date, created_at, updated_at,
  sub_issue_count, sub_issue_done_count, waiting_count, has_cancelled_blocker, has_pending_wakeup, start_deferred, self_completed,
  issue_type_key, custom_fields, property_values, owner_id,
  duplicate_of_id, duplicate_of_identifier, unread, subscribed, subscriber_ids, on_behalf_of_user_id, subscribed_by_agent,
  active_run_status, active_agent_name, pr_count, pr_state, title_revision, description_revision,
  ...issue
}: T) {
  return {
    ...issue,
    titleRevision: title_revision ?? issue.revision,
    descriptionRevision: description_revision ?? issue.revision,
    ...(issue_type_key ? { issueTypeKey: issue_type_key } : {}),
    ...(custom_fields && Object.keys(custom_fields).length > 0 ? { customFields: custom_fields } : {}),
    // Values keyed by issue property ID; read them with readIssuePropertyValue.
    propertyValues: property_values ?? {},
    ...(owner_id ? { ownerId: owner_id } : {}),
    duplicateOfId: duplicate_of_id ?? null,
    duplicateOfIdentifier: duplicate_of_identifier ?? null,
    unread: unread ?? false,
    subscribed: subscribed ?? false,
    subscriberIds: subscriber_ids ?? [],
    ...(on_behalf_of_user_id && { onBehalfOfUserId: on_behalf_of_user_id }),
    ...(subscribed_by_agent && { subscribedByAgent: subscribed_by_agent }),
    ...(active_run_status ? { activeRunStatus: active_run_status } : {}),
    ...(active_agent_name ? { activeAgentName: active_agent_name } : {}),
    ...(pr_count ? { prCount: pr_count } : {}),
    ...(pr_state ? { prState: pr_state } : {}),
    statusKey: status_key, projectId: project_id, parentId: parent_id, startDate: start_date, dueDate: due_date,
    waitingCount: waiting_count, hasCancelledBlocker: has_cancelled_blocker, startDeferred: start_deferred,
    selfCompleted: self_completed === true,
    ...(has_pending_wakeup === undefined ? {} : { hasPendingWakeup: has_pending_wakeup }),
    createdAt: created_at, updatedAt: updated_at, subIssueCount: sub_issue_count, subIssueDoneCount: sub_issue_done_count,
  };
}

export const IssueReactionActorSchema = z.object({
  type: z.string().transform((value): "member" | "agent" | "unknown" =>
    value === "member" || value === "agent" ? value : "unknown"),
  id: z.string(),
});
export type IssueReactionActor = z.infer<typeof IssueReactionActorSchema>;

export const IssueReactionSummarySchema = z.object({
  emoji: z.string(),
  count: z.number().int().nonnegative(),
  actors: z.array(IssueReactionActorSchema).nullish().transform(items => items ?? []),
  reacted_by_me: z.boolean().default(false),
}).transform(({ emoji, count, actors, reacted_by_me }) => ({
  emoji,
  count,
  actors,
  reactedByMe: reacted_by_me,
}));
export type IssueReactionSummary = z.infer<typeof IssueReactionSummarySchema>;

export const IssueReactionsResponseSchema = z.object({
  reactions: z.array(IssueReactionSummarySchema).nullish().transform(items => items ?? []),
});
export type IssueReactionsResponse = z.infer<typeof IssueReactionsResponseSchema>;

export const IssueDuplicateItemSchema = z.object({
  id: z.string(),
  identifier: z.string(),
  title: z.string(),
  status_key: z.string(),
}).transform(({ status_key, ...rest }) => ({
  ...rest,
  statusKey: status_key,
}));
export type IssueDuplicateItem = z.infer<typeof IssueDuplicateItemSchema>;

const IssueDoneCheckSchema = z.object({
  name: z.string(),
  command: z.string(),
  timeout_seconds: z.number().int().positive(),
  passed_at_baseline: z.boolean().default(false),
  latest: z.object({ run_id: z.string(), passed: z.boolean(), exit_code: z.number().int() }).nullish(),
}).transform(({ timeout_seconds, passed_at_baseline, latest, ...check }) => ({
  ...check,
  timeoutSeconds: timeout_seconds,
  passedAtBaseline: passed_at_baseline,
  ...(latest ? { latest: { runId: latest.run_id, passed: latest.passed, exitCode: latest.exit_code } } : {}),
}));
export type IssueDoneCheck = z.infer<typeof IssueDoneCheckSchema>;
export type IssueDoneCheckInput = { name: string; command: string; timeoutSeconds?: number };

export const IssueSchema = issueFields.transform(mapIssue);
export const IssueDetailSchema = issueFields.extend({
  wait_reason: RunWaitReasonSchema.nullish(),
  acceptance_criteria: z.string().optional(),
  attachments: z.array(AttachmentSchema).default([]),
  reactions: z.array(IssueReactionSummarySchema).nullish().transform(items => items ?? []),
  duplicates: z.array(IssueDuplicateItemSchema).nullish().transform(items => items ?? []),
  done_checks: z.array(IssueDoneCheckSchema).nullish().transform(items => items ?? []).catch([]),
})
  .transform(({ acceptance_criteria, wait_reason, reactions, duplicates, done_checks, ...row }) => ({
    ...mapIssue(row),
    ...(acceptance_criteria ? { acceptanceCriteria: acceptance_criteria } : {}),
    ...(wait_reason ? { waitReason: wait_reason } : {}),
    reactions,
    duplicates,
    doneChecks: done_checks,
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
  /** Replaces the issue's done checks; an empty list clears them. */
  doneChecks?: readonly IssueDoneCheckInput[];
};
export type CreateIssueInput = IssueFields & { title: string; description?: string; dependsOn?: readonly string[] };
export type ReviewDeliveryInput = { reviewSummary?: string; reviewCommentId?: string };
/**
 * Text edits carry a revision: `titleRevision` for the title, `descriptionRevision`
 * for the description and its attachments. The legacy `revision` counts both.
 */
type TextRevision =
  | { revision: number; titleRevision?: number; descriptionRevision?: number }
  | { revision?: number; titleRevision: number; descriptionRevision?: number }
  | { revision?: number; titleRevision?: number; descriptionRevision: number };
export type UpdateIssueInput = IssueFields & ReviewDeliveryInput & { deferStart?: boolean } & (
  | (TextRevision & (
    | { title: string; description?: string; descriptionAttachmentIds?: readonly string[] }
    | { title?: string; description: string; descriptionAttachmentIds?: readonly string[] }
    | { title?: string; description?: string; descriptionAttachmentIds: readonly string[] }
  ))
  | { title?: undefined; description?: undefined; descriptionAttachmentIds?: undefined; revision?: number; titleRevision?: number; descriptionRevision?: number }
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

export const ISSUE_ASSIGNEE_TYPES = ["member", "agent", "squad", "unassigned"] as const;
export const IssueAssigneeTypeSchema = z.enum(ISSUE_ASSIGNEE_TYPES);
export type IssueAssigneeType = z.infer<typeof IssueAssigneeTypeSchema>;

export const ISSUE_AGENT_STATUSES = ["running", "waiting", "failed", "idle"] as const;
export const IssueAgentStatusSchema = z.enum(ISSUE_AGENT_STATUSES);
export type IssueAgentStatus = z.infer<typeof IssueAgentStatusSchema>;

export const ISSUE_READ_STATES = ["unread", "read"] as const;
export const IssueReadStateSchema = z.enum(ISSUE_READ_STATES);
export type IssueReadState = z.infer<typeof IssueReadStateSchema>;

export const ISSUE_RELATIONS = ["blocking", "blocked", "has_subtasks", "duplicate"] as const;
export const IssueRelationSchema = z.enum(ISSUE_RELATIONS);
export type IssueRelation = z.infer<typeof IssueRelationSchema>;

export const ISSUE_DUE_FILTERS = ["overdue", "today", "week", "none"] as const;
export const IssueDueFilterSchema = z.enum(ISSUE_DUE_FILTERS);
export type IssueDueFilter = z.infer<typeof IssueDueFilterSchema>;

export const ISSUE_PROJECT_STATUSES = ["planned", "in_progress", "paused", "completed", "cancelled"] as const;
export const IssueProjectStatusSchema = z.enum(ISSUE_PROJECT_STATUSES);
export type IssueProjectStatus = z.infer<typeof IssueProjectStatusSchema>;

export const ISSUE_FILTER_RULE_FIELDS = [
  "status_key", "priority", "type_key", "project_id", "project_status", "assignee", "assignee_type",
  "creator", "label_id", "agent_status", "read_state", "subscribed", "self_completed", "relation", "due", "q",
] as const;
export const IssueFilterRuleFieldSchema = z.enum(ISSUE_FILTER_RULE_FIELDS);
export type IssueFilterRuleField = z.infer<typeof IssueFilterRuleFieldSchema>;

export const IssueFilterRuleSchema = z.object({
  field: IssueFilterRuleFieldSchema,
  op: z.enum(["is", "is_not"]),
  value: z.string(),
});
export type IssueFilterRule = z.infer<typeof IssueFilterRuleSchema>;

export const IssueFilterRulesSchema = z.object({
  op: z.enum(["and", "or"]),
  conditions: z.array(IssueFilterRuleSchema),
});
export type IssueFilterRules = z.infer<typeof IssueFilterRulesSchema>;

export type IssueListFilters = {
  projectId?: string;
  projectIds?: readonly string[];
  statusKey?: string | readonly string[];
  assignee?: "none" | ActorKey;
  assignees?: readonly ("none" | ActorKey)[];
  assigneeType?: IssueAssigneeType;
  priority?: Exclude<Priority, "unknown">;
  priorities?: readonly Exclude<Priority, "unknown">[];
  labelId?: string;
  labelIds?: readonly string[];
  typeKey?: string;
  creator?: ActorKey<"member" | "agent">;
  creators?: readonly ActorKey<"member" | "agent">[];
  parentId?: string;
  createdWindow?: IssueDateWindow;
  updatedWindow?: IssueDateWindow;
  createdAfter?: string;
  updatedAfter?: string;
  agentStatus?: IssueAgentStatus;
  readState?: IssueReadState;
  subscribed?: boolean;
  selfCompleted?: boolean;
  relation?: IssueRelation;
  projectStatus?: IssueProjectStatus;
  due?: IssueDueFilter;
  includeSubtasks?: boolean;
  propertyValues?: Record<string, unknown>;
  filterRules?: IssueFilterRules;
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
    ...(input.doneChecks && {
      done_checks: input.doneChecks.map(check => ({ name: check.name, command: check.command, timeout_seconds: check.timeoutSeconds })),
    }),
    title: input.title, description: input.description, status_key: input.statusKey, priority: input.priority,
    assignee: input.assignee, project_id: input.projectId, parent_id: input.parentId,
    start_date: input.startDate, due_date: input.dueDate, label_ids: input.labelIds,
  };
}

function dedupeSorted(values: readonly string[] | undefined): string[] | undefined {
  if (!values?.length) return undefined;
  return [...new Set(values)].sort();
}

export function normalizeIssueFilters({
  statusKey, sort, limit, projectId, projectIds, assignee, assignees, assigneeType,
  priority, priorities, labelId, labelIds, typeKey, creator, creators, parentId,
  createdWindow, updatedWindow, createdAfter, updatedAfter,
  agentStatus, readState, subscribed, selfCompleted, relation, projectStatus, due, includeSubtasks, filterRules, propertyValues,
  q, order,
}: IssueListFilters) {
  const normalizedRules = filterRules && filterRules.conditions.length > 0
    ? { op: filterRules.op, conditions: filterRules.conditions.map(c => ({ field: c.field, op: c.op, value: c.value })) }
    : undefined;
  const filters = {
    projectId,
    projectIds: dedupeSorted(projectIds),
    assignee,
    assignees: dedupeSorted(assignees),
    assigneeType,
    priority,
    priorities: dedupeSorted(priorities),
    labelId,
    labelIds: dedupeSorted(labelIds),
    typeKey,
    creator,
    creators: dedupeSorted(creators),
    parentId,
    createdWindow, updatedWindow, createdAfter, updatedAfter,
    agentStatus, readState,
    subscribed: subscribed === undefined ? undefined : subscribed,
    selfCompleted: selfCompleted === undefined ? undefined : selfCompleted,
    relation, projectStatus, due,
    includeSubtasks: includeSubtasks === false ? false : undefined,
    propertyValues,
    filterRules: normalizedRules,
    q, order,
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
  if (filters.projectId !== undefined) query.append("project_id", filters.projectId);
  for (const id of filters.projectIds ?? []) {
    if (id !== filters.projectId) query.append("project_id", id);
  }
  for (const key of filters.statusKey) query.append("status_key", key);
  if (filters.assignee !== undefined) query.append("assignee", filters.assignee);
  for (const ref of filters.assignees ?? []) {
    if (ref !== filters.assignee) query.append("assignee", ref);
  }
  if (filters.assigneeType !== undefined) query.set("assignee_type", filters.assigneeType);
  if (filters.priority !== undefined) query.append("priority", filters.priority);
  for (const p of filters.priorities ?? []) {
    if (p !== filters.priority) query.append("priority", p);
  }
  if (filters.labelId !== undefined) query.append("label_id", filters.labelId);
  for (const id of filters.labelIds ?? []) {
    if (id !== filters.labelId) query.append("label_id", id);
  }
  if (filters.typeKey !== undefined) query.set("type_key", filters.typeKey);
  if (filters.creator !== undefined) query.append("creator", filters.creator);
  for (const ref of filters.creators ?? []) {
    if (ref !== filters.creator) query.append("creator", ref);
  }
  if (filters.parentId !== undefined) query.set("parent_id", filters.parentId);
  if (filters.createdWindow !== undefined) query.set("created_window", filters.createdWindow);
  if (filters.updatedWindow !== undefined) query.set("updated_window", filters.updatedWindow);
  if (filters.createdAfter !== undefined) query.set("created_after", filters.createdAfter);
  if (filters.updatedAfter !== undefined) query.set("updated_after", filters.updatedAfter);
  if (filters.agentStatus !== undefined) query.set("agent_status", filters.agentStatus);
  if (filters.readState !== undefined) query.set("read_state", filters.readState);
  if (filters.subscribed !== undefined) query.set("subscribed", filters.subscribed ? "true" : "false");
  if (filters.selfCompleted !== undefined) query.set("self_completed", filters.selfCompleted ? "true" : "false");
  if (filters.relation !== undefined) query.set("relation", filters.relation);
  if (filters.projectStatus !== undefined) query.set("project_status", filters.projectStatus);
  if (filters.due !== undefined) query.set("due", filters.due);
  if (filters.includeSubtasks === false) query.set("include_subtasks", "false");
  if (filters.propertyValues !== undefined) query.set("property_values", JSON.stringify(filters.propertyValues));
  if (filters.filterRules !== undefined) query.set("filter_rules", JSON.stringify(filters.filterRules));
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
  code: z.string().nullish().transform(code => code ?? ""),
  field: z.string().nullish().transform(field => field ?? ""),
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
  removeLabelIds?: readonly string[];
  clearLabels?: boolean;
  startDate?: string;
  clearStartDate?: boolean;
  dueDate?: string;
  clearDueDate?: boolean;
  parentId?: string;
  clearParent?: boolean;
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
    ...(input.removeLabelIds !== undefined ? { remove_label_ids: [...input.removeLabelIds] } : {}),
    ...(input.clearLabels !== undefined ? { clear_labels: input.clearLabels } : {}),
    ...(input.startDate !== undefined ? { start_date: input.startDate } : {}),
    ...(input.clearStartDate !== undefined ? { clear_start_date: input.clearStartDate } : {}),
    ...(input.dueDate !== undefined ? { due_date: input.dueDate } : {}),
    ...(input.clearDueDate !== undefined ? { clear_due_date: input.clearDueDate } : {}),
    ...(input.parentId !== undefined ? { parent_id: input.parentId } : {}),
    ...(input.clearParent !== undefined ? { clear_parent: input.clearParent } : {}),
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

export const IssueSubscriberManageResultSchema = z.object({
  user_id: z.string(),
  subscribed: z.boolean(),
  subscriber_ids: z.array(z.string()).nullish().transform(ids => ids ?? []),
}).transform(({ user_id, subscribed, subscriber_ids }) => ({
  userId: user_id,
  subscribed,
  subscriberIds: subscriber_ids,
}));
export type IssueSubscriberManageResult = z.infer<typeof IssueSubscriberManageResultSchema>;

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
