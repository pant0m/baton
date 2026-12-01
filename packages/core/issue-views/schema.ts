import { z } from "zod";
import { timestamp } from "../api/work-fields";
import { IssueDateWindowSchema } from "../issues/schema";
import type { IssueView, IssueViewFilters, IssueViewState } from "../issues/view-store";

/** What a saved view stores: how one issue page is laid out and filtered. It never holds issues. */
export type IssueViewSnapshot = {
  layout: IssueView;
  hiddenColumns: readonly string[];
  filters: IssueViewFilters;
};

const unavailableNames = {
  project_id: "projectId", assignee: "assignee", label_id: "labelId", type_key: "typeKey", status_keys: "statusKey",
} as const;
export type UnavailableIssueViewFilter = typeof unavailableNames[keyof typeof unavailableNames];

export const SavedIssueViewFiltersSchema = z.object({
  q: z.string().optional(),
  project_id: z.string().optional(),
  assignee: z.union([z.literal("none"), z.templateLiteral([z.enum(["member", "agent", "squad"]), ":", z.string()])])
    .optional().catch(undefined),
  priority: z.enum(["none", "low", "medium", "high", "urgent"]).optional().catch(undefined),
  label_id: z.string().optional(),
  type_key: z.string().optional(),
  created_window: IssueDateWindowSchema.optional().catch(undefined),
  updated_window: IssueDateWindowSchema.optional().catch(undefined),
  status_keys: z.array(z.string()).default([]),
  hidden_columns: z.array(z.string()).default([]),
});

export const IssueViewLayoutSchema = z.enum(["board", "swimlane", "list", "gantt"]);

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
  created_at: timestamp,
  updated_at: timestamp,
}).transform(({ project_id, filters, unavailable_filters, created_at, updated_at, ...view }) => {
  const mapped: IssueViewFilters = { statusKey: filters.status_keys };
  if (filters.q !== undefined) mapped.q = filters.q;
  if (filters.project_id !== undefined) mapped.projectId = filters.project_id;
  if (filters.assignee !== undefined) mapped.assignee = filters.assignee;
  if (filters.priority !== undefined) mapped.priority = filters.priority;
  if (filters.label_id !== undefined) mapped.labelId = filters.label_id;
  if (filters.type_key !== undefined) mapped.typeKey = filters.type_key;
  if (filters.created_window !== undefined) mapped.createdWindow = filters.created_window;
  if (filters.updated_window !== undefined) mapped.updatedWindow = filters.updated_window;
  return {
    ...view,
    projectId: project_id,
    filters: mapped,
    hiddenColumns: filters.hidden_columns,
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

export function savedIssueViewBody(input: CreateSavedIssueViewInput | UpdateSavedIssueViewInput) {
  const projectId = "projectId" in input ? input.projectId : undefined;
  const { snapshot } = input;
  return {
    name: input.name,
    project_id: projectId,
    shared: input.shared,
    layout: snapshot?.layout,
    filters: snapshot && {
      q: snapshot.filters.q?.trim() || undefined,
      project_id: projectId === undefined ? snapshot.filters.projectId : undefined,
      assignee: snapshot.filters.assignee,
      priority: snapshot.filters.priority,
      label_id: snapshot.filters.labelId,
      type_key: snapshot.filters.typeKey || undefined,
      ...(snapshot.filters.createdWindow ? { created_window: snapshot.filters.createdWindow } : {}),
      ...(snapshot.filters.updatedWindow ? { updated_window: snapshot.filters.updatedWindow } : {}),
      status_keys: [...snapshot.filters.statusKey ?? []],
      hidden_columns: [...snapshot.hiddenColumns],
    },
  };
}

/** Reads the layout and filters one page currently shows. A project page fixes its project, so it has no project filter. */
export function issueViewSnapshot(
  state: Pick<IssueViewState, "view" | "hiddenColumns" | "filters">, projectId: string | undefined,
): IssueViewSnapshot {
  if (projectId === undefined) return { layout: state.view, hiddenColumns: state.hiddenColumns, filters: state.filters.workspace };
  const filters = { ...(Object.hasOwn(state.filters.projects, projectId) ? state.filters.projects[projectId] : undefined) };
  delete filters.projectId;
  return { layout: state.view, hiddenColumns: state.hiddenColumns, filters };
}

const sameSet = (a: readonly string[] = [], b: readonly string[] = []) => {
  const left = new Set(a);
  const right = new Set(b);
  return left.size === right.size && [...left].every(item => right.has(item));
};

/** Tells whether two snapshots select and show the same thing, ignoring order and empty values. */
export function sameIssueViewSnapshot(a: IssueViewSnapshot, b: IssueViewSnapshot): boolean {
  const text = (value: string | undefined) => value?.trim() || undefined;
  return a.layout === b.layout && sameSet(a.hiddenColumns, b.hiddenColumns) &&
    text(a.filters.q) === text(b.filters.q) &&
    (a.filters.projectId || undefined) === (b.filters.projectId || undefined) &&
    a.filters.assignee === b.filters.assignee && a.filters.priority === b.filters.priority &&
    (a.filters.labelId || undefined) === (b.filters.labelId || undefined) &&
    (a.filters.typeKey || undefined) === (b.filters.typeKey || undefined) &&
    (a.filters.createdWindow || undefined) === (b.filters.createdWindow || undefined) &&
    (a.filters.updatedWindow || undefined) === (b.filters.updatedWindow || undefined) &&
    sameSet(a.filters.statusKey, b.filters.statusKey);
}
