import { z } from "zod";
import { timestamp } from "../api/work-fields";
import {
  IssueAgentStatusSchema, IssueAssigneeTypeSchema, IssueDateWindowSchema, IssueDueFilterSchema,
  IssueFilterRulesSchema, IssueProjectStatusSchema, IssueReadStateSchema, IssueRelationSchema,
} from "../issues/schema";
import {
  CardPropertyKeySchema, DEFAULT_CARD_PROPERTIES, DEFAULT_ISSUE_DISPLAY,
  type CardPropertyKey, type IssueGroupBy, type IssueSortBy, type IssueSortDir, type IssueSwimlaneBy,
  type IssueView, type IssueViewFilters, type IssueViewState,
} from "../issues/view-store";

/** What a saved view stores: how one issue page is laid out and filtered. It never holds issues. */
export type IssueViewSnapshot = {
  layout: IssueView;
  hiddenColumns: readonly string[];
  filters: IssueViewFilters;
  groupBy?: IssueGroupBy;
  swimlaneBy?: IssueSwimlaneBy;
  sortBy?: IssueSortBy;
  sortDir?: IssueSortDir;
  includeSubtasks?: boolean;
  cardProperties?: readonly CardPropertyKey[];
  pinned?: boolean;
};

const unavailableNames = {
  project_id: "projectId", assignee: "assignee", label_id: "labelId", type_key: "typeKey", status_keys: "statusKey",
} as const;
export type UnavailableIssueViewFilter = typeof unavailableNames[keyof typeof unavailableNames];

const actorKeySchema = z.templateLiteral([z.enum(["member", "agent", "squad"]), ":", z.string()]);
const creatorKeySchema = z.templateLiteral([z.enum(["member", "agent"]), ":", z.string()]);
const assigneeSchema = z.union([z.literal("none"), actorKeySchema]);
const priorityEnum = z.enum(["none", "low", "medium", "high", "urgent"]);

export const SavedIssueViewFiltersSchema = z.object({
  q: z.string().optional(),
  project_id: z.string().optional(),
  project_ids: z.array(z.string()).optional(),
  assignee: assigneeSchema.optional().catch(undefined),
  assignees: z.array(assigneeSchema).optional().catch(undefined),
  assignee_type: IssueAssigneeTypeSchema.optional().catch(undefined),
  priority: priorityEnum.optional().catch(undefined),
  priorities: z.array(priorityEnum).optional().catch(undefined),
  label_id: z.string().optional(),
  label_ids: z.array(z.string()).optional(),
  type_key: z.string().optional(),
  creator: creatorKeySchema.optional().catch(undefined),
  creators: z.array(creatorKeySchema).optional().catch(undefined),
  created_window: IssueDateWindowSchema.optional().catch(undefined),
  updated_window: IssueDateWindowSchema.optional().catch(undefined),
  agent_status: IssueAgentStatusSchema.optional().catch(undefined),
  read_state: IssueReadStateSchema.optional().catch(undefined),
  subscribed: z.boolean().optional(),
  self_completed: z.boolean().optional(),
  relation: IssueRelationSchema.optional().catch(undefined),
  project_status: IssueProjectStatusSchema.optional().catch(undefined),
  due: IssueDueFilterSchema.optional().catch(undefined),
  property_values: z.record(z.string(), z.unknown()).optional().catch(undefined),
  filter_rules: IssueFilterRulesSchema.optional().catch(undefined),
  status_keys: z.array(z.string()).default([]),
  hidden_columns: z.array(z.string()).default([]),
  group_by: z.enum(["status", "assignee", "priority", "project", "none"]).optional().catch(undefined),
  swimlane_by: z.enum(["parent", "assignee", "priority", "project"]).optional().catch(undefined),
  sort_by: z.enum(["position", "updated", "created", "priority", "number"]).optional().catch(undefined),
  sort_dir: z.enum(["asc", "desc"]).optional().catch(undefined),
  include_subtasks: z.boolean().optional(),
  card_properties: z.array(CardPropertyKeySchema).optional().catch(undefined),
  card_updated_at: z.boolean().optional().catch(undefined),
  pinned: z.boolean().optional(),
});

export function mapSavedIssueFilters(filters: z.output<typeof SavedIssueViewFiltersSchema>): IssueViewFilters {
  const mapped: IssueViewFilters = { statusKey: filters.status_keys };
  if (filters.property_values !== undefined) mapped.propertyValues = filters.property_values;
  if (filters.q !== undefined) mapped.q = filters.q;
  if (filters.project_id !== undefined) mapped.projectId = filters.project_id;
  if (filters.project_ids !== undefined) mapped.projectIds = filters.project_ids;
  if (filters.assignee !== undefined) mapped.assignee = filters.assignee;
  if (filters.assignees !== undefined) mapped.assignees = filters.assignees;
  if (filters.assignee_type !== undefined) mapped.assigneeType = filters.assignee_type;
  if (filters.priority !== undefined) mapped.priority = filters.priority;
  if (filters.priorities !== undefined) mapped.priorities = filters.priorities;
  if (filters.label_id !== undefined) mapped.labelId = filters.label_id;
  if (filters.label_ids !== undefined) mapped.labelIds = filters.label_ids;
  if (filters.type_key !== undefined) mapped.typeKey = filters.type_key;
  if (filters.creator !== undefined) mapped.creator = filters.creator;
  if (filters.creators !== undefined) mapped.creators = filters.creators;
  if (filters.created_window !== undefined) mapped.createdWindow = filters.created_window;
  if (filters.updated_window !== undefined) mapped.updatedWindow = filters.updated_window;
  if (filters.agent_status !== undefined) mapped.agentStatus = filters.agent_status;
  if (filters.read_state !== undefined) mapped.readState = filters.read_state;
  if (filters.subscribed !== undefined) mapped.subscribed = filters.subscribed;
  if (filters.self_completed !== undefined) mapped.selfCompleted = filters.self_completed;
  if (filters.relation !== undefined) mapped.relation = filters.relation;
  if (filters.project_status !== undefined) mapped.projectStatus = filters.project_status;
  if (filters.due !== undefined) mapped.due = filters.due;
  if (filters.filter_rules !== undefined) mapped.filterRules = filters.filter_rules;
  return mapped;
}

export const IssueViewLayoutSchema = z.enum(["board", "swimlane", "list", "table", "gantt"]);

export const SavedIssueViewSchema = z.object({
  id: z.string(),
  name: z.string(),
  project_id: z.string().nullable().default(null),
  layout: IssueViewLayoutSchema.catch("board"),
  filters: SavedIssueViewFiltersSchema,
  unavailable_filters: z.array(z.string()).default([]),
  shared: z.boolean(),
  owner: z.object({ id: z.string(), name: z.string() }),
  mine: z.boolean(),
  issue_count: z.number().int().nonnegative().optional(),
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({ project_id, filters, unavailable_filters, issue_count, created_at, updated_at, ...view }) => {
  const mapped = mapSavedIssueFilters(filters);
  return {
    ...view,
    projectId: project_id,
    filters: mapped,
    hiddenColumns: filters.hidden_columns,
    ...(filters.group_by !== undefined ? { groupBy: filters.group_by } : {}),
    ...(filters.swimlane_by !== undefined ? { swimlaneBy: filters.swimlane_by } : {}),
    ...(filters.sort_by !== undefined ? { sortBy: filters.sort_by } : {}),
    ...(filters.sort_dir !== undefined ? { sortDir: filters.sort_dir } : {}),
    ...(filters.include_subtasks !== undefined ? { includeSubtasks: filters.include_subtasks } : {}),
    ...(filters.card_updated_at
      ? { cardProperties: [...new Set([...filters.card_properties ?? [], "updatedAt" as const])] }
      : filters.card_properties !== undefined ? { cardProperties: filters.card_properties } : {}),
    ...(filters.pinned !== undefined ? { pinned: filters.pinned } : {}),
    ...(issue_count !== undefined ? { issueCount: issue_count } : {}),
    unavailableFilters: unavailable_filters.flatMap((name): UnavailableIssueViewFilter[] =>
      Object.hasOwn(unavailableNames, name) ? [unavailableNames[name as keyof typeof unavailableNames]] : []),
    createdAt: created_at,
    updatedAt: updated_at,
  };
});

export const SavedIssueViewListSchema = z.object({ views: z.array(SavedIssueViewSchema) });

export type SavedIssueView = z.infer<typeof SavedIssueViewSchema>;
export type SavedIssueViewList = z.infer<typeof SavedIssueViewListSchema>;
export type CreateSavedIssueViewInput = { name: string; projectId?: string; shared?: boolean; snapshot: IssueViewSnapshot };
export type UpdateSavedIssueViewInput = { name?: string; shared?: boolean; snapshot?: IssueViewSnapshot };

function isDefaultCardProperties(props: readonly CardPropertyKey[] | undefined): boolean {
  if (!props) return true;
  if (props.length !== DEFAULT_CARD_PROPERTIES.length) return false;
  return DEFAULT_CARD_PROPERTIES.every(k => props.includes(k));
}

export function savedIssueViewBody(input: CreateSavedIssueViewInput | UpdateSavedIssueViewInput) {
  const projectId = "projectId" in input ? input.projectId : undefined;
  const { snapshot } = input;
  const cardProperties = snapshot?.cardProperties;
  return {
    name: input.name,
    project_id: projectId,
    shared: input.shared,
    layout: snapshot?.layout,
    filters: snapshot && {
      q: snapshot.filters.q?.trim() || undefined,
      project_id: projectId === undefined ? snapshot.filters.projectId : undefined,
      ...(projectId === undefined && snapshot.filters.projectIds?.length ? { project_ids: [...snapshot.filters.projectIds] } : {}),
      assignee: snapshot.filters.assignee,
      ...(snapshot.filters.assignees?.length ? { assignees: [...snapshot.filters.assignees] } : {}),
      ...(snapshot.filters.assigneeType ? { assignee_type: snapshot.filters.assigneeType } : {}),
      priority: snapshot.filters.priority,
      ...(snapshot.filters.priorities?.length ? { priorities: [...snapshot.filters.priorities] } : {}),
      label_id: snapshot.filters.labelId,
      ...(snapshot.filters.labelIds?.length ? { label_ids: [...snapshot.filters.labelIds] } : {}),
      type_key: snapshot.filters.typeKey || undefined,
      ...(snapshot.filters.creator ? { creator: snapshot.filters.creator } : {}),
      ...(snapshot.filters.creators?.length ? { creators: [...snapshot.filters.creators] } : {}),
      ...(snapshot.filters.createdWindow ? { created_window: snapshot.filters.createdWindow } : {}),
      ...(snapshot.filters.updatedWindow ? { updated_window: snapshot.filters.updatedWindow } : {}),
      ...(snapshot.filters.agentStatus ? { agent_status: snapshot.filters.agentStatus } : {}),
      ...(snapshot.filters.readState ? { read_state: snapshot.filters.readState } : {}),
      ...(snapshot.filters.subscribed !== undefined ? { subscribed: snapshot.filters.subscribed } : {}),
      ...(snapshot.filters.selfCompleted !== undefined ? { self_completed: snapshot.filters.selfCompleted } : {}),
      ...(snapshot.filters.relation ? { relation: snapshot.filters.relation } : {}),
      ...(snapshot.filters.projectStatus ? { project_status: snapshot.filters.projectStatus } : {}),
      ...(snapshot.filters.due ? { due: snapshot.filters.due } : {}),
      ...(snapshot.filters.propertyValues ? { property_values: snapshot.filters.propertyValues } : {}),
      ...(snapshot.filters.filterRules && snapshot.filters.filterRules.conditions.length > 0
        ? { filter_rules: snapshot.filters.filterRules } : {}),
      ...(snapshot.groupBy && snapshot.groupBy !== DEFAULT_ISSUE_DISPLAY.groupBy ? { group_by: snapshot.groupBy } : {}),
      ...(snapshot.swimlaneBy && snapshot.swimlaneBy !== DEFAULT_ISSUE_DISPLAY.swimlaneBy ? { swimlane_by: snapshot.swimlaneBy } : {}),
      ...(snapshot.sortBy && snapshot.sortBy !== DEFAULT_ISSUE_DISPLAY.sortBy ? { sort_by: snapshot.sortBy } : {}),
      ...(snapshot.sortBy && snapshot.sortBy !== "position" && snapshot.sortDir ? { sort_dir: snapshot.sortDir } : {}),
      ...(snapshot.includeSubtasks === false ? { include_subtasks: false } : {}),
      ...(cardProperties && !isDefaultCardProperties(cardProperties) ? {
        card_properties: cardProperties.filter(key => key !== "updatedAt"),
        ...(cardProperties.includes("updatedAt") && { card_updated_at: true }),
      } : {}),
      ...(snapshot.pinned !== undefined ? { pinned: snapshot.pinned } : {}),
      status_keys: [...snapshot.filters.statusKey ?? []],
      hidden_columns: [...snapshot.hiddenColumns],
    },
  };
}

/** Reads the layout and filters one page currently shows. A project page fixes its project, so it has no project filter. */
/** The snapshot that reproduces a saved view as stored, with optional field overrides. */
export function savedIssueViewSnapshot(view: SavedIssueView, overrides?: Partial<IssueViewSnapshot>): IssueViewSnapshot {
  return {
    layout: view.layout,
    hiddenColumns: view.hiddenColumns,
    filters: view.filters,
    groupBy: view.groupBy,
    swimlaneBy: view.swimlaneBy,
    sortBy: view.sortBy,
    sortDir: view.sortDir,
    includeSubtasks: view.includeSubtasks,
    cardProperties: view.cardProperties,
    pinned: view.pinned,
    ...overrides,
  };
}

export function issueViewSnapshot(
  state: Pick<IssueViewState, "view" | "hiddenColumns" | "filters"> & Partial<Pick<
    IssueViewState,
    "groupBy" | "swimlaneBy" | "sortBy" | "sortDir" | "includeSubtasks" | "cardProperties"
  >>,
  projectId: string | undefined,
): IssueViewSnapshot {
  const display = {
    ...(state.groupBy && state.groupBy !== DEFAULT_ISSUE_DISPLAY.groupBy ? { groupBy: state.groupBy } : {}),
    ...(state.swimlaneBy && state.swimlaneBy !== DEFAULT_ISSUE_DISPLAY.swimlaneBy ? { swimlaneBy: state.swimlaneBy } : {}),
    ...(state.sortBy && state.sortBy !== DEFAULT_ISSUE_DISPLAY.sortBy ? { sortBy: state.sortBy, sortDir: state.sortDir } : {}),
    ...(state.includeSubtasks === false ? { includeSubtasks: false } : {}),
    ...(state.cardProperties && !isDefaultCardProperties(state.cardProperties) ? { cardProperties: state.cardProperties } : {}),
  };
  if (projectId === undefined) return { layout: state.view, hiddenColumns: state.hiddenColumns, filters: state.filters.workspace, ...display };
  const filters = { ...(Object.hasOwn(state.filters.projects, projectId) ? state.filters.projects[projectId] : undefined) };
  delete filters.projectId;
  delete filters.projectIds;
  return { layout: state.view, hiddenColumns: state.hiddenColumns, filters, ...display };
}

const sameSet = (a: readonly string[] = [], b: readonly string[] = []) => {
  const left = new Set(a);
  const right = new Set(b);
  return left.size === right.size && [...left].every(item => right.has(item));
};

/** Tells whether two snapshots select and show the same thing, ignoring order and empty values. */
export function sameIssueViewSnapshot(a: IssueViewSnapshot, b: IssueViewSnapshot): boolean {
  const text = (value: string | undefined) => value?.trim() || undefined;
  const rulesKey = (v: IssueViewFilters["filterRules"]) => v && v.conditions.length > 0 ? JSON.stringify(v) : "";
  return a.layout === b.layout && sameSet(a.hiddenColumns, b.hiddenColumns) &&
    (a.groupBy ?? DEFAULT_ISSUE_DISPLAY.groupBy) === (b.groupBy ?? DEFAULT_ISSUE_DISPLAY.groupBy) &&
    (a.swimlaneBy ?? DEFAULT_ISSUE_DISPLAY.swimlaneBy) === (b.swimlaneBy ?? DEFAULT_ISSUE_DISPLAY.swimlaneBy) &&
    (a.sortBy ?? DEFAULT_ISSUE_DISPLAY.sortBy) === (b.sortBy ?? DEFAULT_ISSUE_DISPLAY.sortBy) &&
    ((a.sortBy ?? "position") === "position" || (a.sortDir ?? "desc") === (b.sortDir ?? "desc")) &&
    (a.includeSubtasks ?? true) === (b.includeSubtasks ?? true) &&
    sameSet(a.cardProperties ?? DEFAULT_CARD_PROPERTIES, b.cardProperties ?? DEFAULT_CARD_PROPERTIES) &&
    text(a.filters.q) === text(b.filters.q) &&
    (a.filters.projectId || undefined) === (b.filters.projectId || undefined) &&
    sameSet(a.filters.projectIds, b.filters.projectIds) &&
    a.filters.assignee === b.filters.assignee &&
    sameSet(a.filters.assignees, b.filters.assignees) &&
    a.filters.assigneeType === b.filters.assigneeType &&
    a.filters.priority === b.filters.priority &&
    sameSet(a.filters.priorities, b.filters.priorities) &&
    (a.filters.labelId || undefined) === (b.filters.labelId || undefined) &&
    sameSet(a.filters.labelIds, b.filters.labelIds) &&
    (a.filters.typeKey || undefined) === (b.filters.typeKey || undefined) &&
    a.filters.creator === b.filters.creator &&
    sameSet(a.filters.creators, b.filters.creators) &&
    (a.filters.createdWindow || undefined) === (b.filters.createdWindow || undefined) &&
    (a.filters.updatedWindow || undefined) === (b.filters.updatedWindow || undefined) &&
    a.filters.agentStatus === b.filters.agentStatus &&
    a.filters.readState === b.filters.readState &&
    a.filters.subscribed === b.filters.subscribed &&
    a.filters.selfCompleted === b.filters.selfCompleted &&
    a.filters.relation === b.filters.relation &&
    a.filters.projectStatus === b.filters.projectStatus &&
    a.filters.due === b.filters.due &&
    JSON.stringify(a.filters.propertyValues) === JSON.stringify(b.filters.propertyValues) &&
    rulesKey(a.filters.filterRules) === rulesKey(b.filters.filterRules) &&
    sameSet(a.filters.statusKey, b.filters.statusKey);
}
