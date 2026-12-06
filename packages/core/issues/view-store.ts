import { createJSONStorage, persist } from "zustand/middleware";
import { z } from "zod";
import { createStore } from "zustand/vanilla";
import type { StorageAdapter } from "../platform/storage";
import {
  IssueAgentStatusSchema, IssueAssigneeTypeSchema, IssueDateWindowSchema, IssueDueFilterSchema,
  IssueFilterRulesSchema, IssueProjectStatusSchema, IssueReadStateSchema, IssueRelationSchema,
  type IssueListFilters,
} from "./schema";

export type IssueView = "board" | "swimlane" | "list" | "table" | "gantt";
export type IssueGroupBy = "status" | "assignee" | "priority" | "project" | "none";
export type IssueSwimlaneBy = "parent" | "assignee" | "priority" | "project";
export type IssueSortBy = "position" | "updated" | "created" | "priority" | "number";
export type IssueSortDir = "asc" | "desc";

const issueSectionSchema = z.enum(["summon", "handoff", "deliverables", "usage"]);
export type IssueSection = z.infer<typeof issueSectionSchema>;

export const CARD_PROPERTY_KEYS = [
  "priority", "description", "assignee", "updatedAt", "startDate", "dueDate", "project", "labels", "subtasks", "pr",
] as const;
export type CardPropertyKey = typeof CARD_PROPERTY_KEYS[number];
export const CardPropertyKeySchema = z.enum(CARD_PROPERTY_KEYS);
const previousCardDefaults = ["priority", "assignee", "labels", "subtasks", "pr"] as const;
export const DEFAULT_CARD_PROPERTIES: readonly CardPropertyKey[] = [
  ...previousCardDefaults, "updatedAt",
];

export type IssueViewFilters = Pick<
  IssueListFilters,
  | "projectId" | "projectIds" | "assignee" | "assignees" | "assigneeType"
  | "priority" | "priorities" | "labelId" | "labelIds" | "typeKey"
  | "creator" | "creators" | "createdWindow" | "updatedWindow"
  | "agentStatus" | "readState" | "subscribed" | "selfCompleted" | "relation" | "projectStatus" | "due"
  | "filterRules" | "propertyValues" | "q"
> & {
  statusKey?: readonly string[];
};

export type IssueDisplayOptions = {
  groupBy: IssueGroupBy;
  swimlaneBy: IssueSwimlaneBy;
  sortBy: IssueSortBy;
  sortDir: IssueSortDir;
  includeSubtasks: boolean;
  cardProperties: readonly CardPropertyKey[];
};

export const DEFAULT_ISSUE_DISPLAY: IssueDisplayOptions = {
  groupBy: "status",
  swimlaneBy: "parent",
  sortBy: "position",
  sortDir: "desc",
  includeSubtasks: true,
  cardProperties: DEFAULT_CARD_PROPERTIES,
};

const projectListDisplaySchema = z.object({
  layout: z.enum(["table", "board"]).catch("table"),
  groupBy: z.enum(["none", "folder", "status", "priority", "lead"]).catch("none"),
  sortField: z.enum(["default", "name", "status", "priority", "progress", "startDate", "targetDate", "updatedAt"]).catch("default"),
  sortDir: z.enum(["asc", "desc"]).catch("asc"),
  columns: z.array(z.enum(["priority", "lead", "progress", "startDate", "targetDate", "updatedAt"]))
    .transform(columns => [...new Set(columns)])
    .catch(["priority", "lead", "progress", "targetDate"]),
});

export type ProjectListDisplay = z.infer<typeof projectListDisplaySchema>;

export const DEFAULT_PROJECT_LIST_DISPLAY: ProjectListDisplay = {
  layout: "table", groupBy: "none", sortField: "default", sortDir: "asc", columns: ["priority", "lead", "progress", "targetDate"],
};

function parseProjectListDisplay(raw: unknown): ProjectListDisplay {
  if (!raw || typeof raw !== "object") return DEFAULT_PROJECT_LIST_DISPLAY;
  const value = raw as Record<string, unknown>;
  const columns = Array.isArray(value.columns) && value.columns.every(item => typeof item === "string")
    ? value.columns.filter(item => projectListDisplaySchema.shape.columns.safeParse([item]).success) : value.columns;
  return projectListDisplaySchema.parse({ ...DEFAULT_PROJECT_LIST_DISPLAY, ...value, columns: columns ?? DEFAULT_PROJECT_LIST_DISPLAY.columns });
}

export type IssueViewState = IssueDisplayOptions & {
  view: IssueView;
  hiddenColumns: readonly string[];
  /** Issue property IDs the table shows as columns; the table orders them like the workspace does. */
  propertyColumns: readonly string[];
  collapsedColumns: readonly string[];
  collapsedColumnsConfigured: boolean;
  expandedIssueSections: readonly IssueSection[];
  issueDetailSidebarOpen: boolean;
  projectList: ProjectListDisplay;
  filters: {
    workspace: IssueViewFilters;
    projects: Readonly<Record<string, IssueViewFilters | undefined>>;
  };
  /** The saved view selected on each page. Only the ID is kept; the view itself is server data. */
  activeViews: {
    workspace?: string;
    projects: Readonly<Record<string, string | undefined>>;
  };
  setView(view: IssueView): void;
  setGroupBy(groupBy: IssueGroupBy): void;
  setSwimlaneBy(swimlaneBy: IssueSwimlaneBy): void;
  setSort(sortBy: IssueSortBy, sortDir?: IssueSortDir): void;
  setIncludeSubtasks(include: boolean): void;
  toggleCardProperty(prop: CardPropertyKey): void;
  setCardProperties(props: readonly CardPropertyKey[]): void;
  toggleColumn(statusKey: string): void;
  togglePropertyColumn(propertyId: string): void;
  toggleCollapsedColumn(statusKey: string): void;
  setCollapsedColumns(keys: readonly string[], options?: { configured?: boolean }): void;
  setIssueSectionOpen(section: IssueSection, open: boolean): void;
  setIssueDetailSidebarOpen(open: boolean): void;
  toggleIssueDetailSidebar(): void;
  setProjectListDisplay(patch: Partial<ProjectListDisplay>): void;
  setFilters(projectId: string | undefined, filters: IssueViewFilters): void;
  /** Shows a saved view on one page. Filters remembered for other pages stay as they are. */
  applyView(projectId: string | undefined, view: AppliedIssueView): void;
  setActiveView(projectId: string | undefined, id: string | undefined): void;
};

export type AppliedIssueView = {
  id: string;
  layout: IssueView;
  hiddenColumns: readonly string[];
  filters: IssueViewFilters;
  groupBy?: IssueGroupBy;
  swimlaneBy?: IssueSwimlaneBy;
  sortBy?: IssueSortBy;
  sortDir?: IssueSortDir;
  includeSubtasks?: boolean;
  cardProperties?: readonly CardPropertyKey[];
};

const actorKeyRef = z.templateLiteral([z.enum(["member", "agent", "squad"]), ":", z.string()]);
const creatorKeyRef = z.templateLiteral([z.enum(["member", "agent"]), ":", z.string()]);
const assigneeRef = z.union([z.literal("none"), actorKeyRef]);
const priorityEnum = z.enum(["none", "low", "medium", "high", "urgent"]);

const savedFilter = z.object({
  projectId: z.string().optional(),
  projectIds: z.array(z.string()).optional(),
  labelId: z.string().optional(),
  labelIds: z.array(z.string()).optional(),
  typeKey: z.string().optional(),
  q: z.string().optional(),
  statusKey: z.array(z.string()).optional(),
  priority: priorityEnum.optional(),
  priorities: z.array(priorityEnum).optional(),
  assignee: assigneeRef.optional(),
  assignees: z.array(assigneeRef).optional(),
  assigneeType: IssueAssigneeTypeSchema.optional(),
  creator: creatorKeyRef.optional(),
  creators: z.array(creatorKeyRef).optional(),
  createdWindow: IssueDateWindowSchema.optional(),
  updatedWindow: IssueDateWindowSchema.optional(),
  agentStatus: IssueAgentStatusSchema.optional(),
  readState: IssueReadStateSchema.optional(),
  subscribed: z.boolean().optional(),
  selfCompleted: z.boolean().optional(),
  relation: IssueRelationSchema.optional(),
  projectStatus: IssueProjectStatusSchema.optional(),
  due: IssueDueFilterSchema.optional(),
  propertyValues: z.record(z.string(), z.unknown()).optional(),
  filterRules: IssueFilterRulesSchema.optional(),
});
const savedFilters = z.object({ workspace: savedFilter, projects: z.record(z.string(), savedFilter) });
const savedActiveViews = z.object({ workspace: z.string().optional(), projects: z.record(z.string(), z.string()) });

const groupBySchema = z.enum(["status", "assignee", "priority", "project", "none"]);
const swimlaneBySchema = z.enum(["parent", "assignee", "priority", "project"]);
const sortBySchema = z.enum(["position", "updated", "created", "priority", "number"]);
const sortDirSchema = z.enum(["asc", "desc"]);

function withActiveView(active: IssueViewState["activeViews"], projectId: string | undefined, id: string | undefined) {
  if (projectId === undefined) return { ...(id !== undefined && { workspace: id }), projects: active.projects };
  const projects = { ...active.projects };
  if (id === undefined) delete projects[projectId];
  else projects[projectId] = id;
  return { ...active, projects };
}

export function createIssueViewStore(storage: StorageAdapter, workspaceId: string, memberId: string) {
  const oldKey = `baton.issue-view.${workspaceId}`;
  const key = `${oldKey}.${memberId}`;
  if (storage.getItem(key) === null) {
    // Earlier versions only persisted display preferences in the workspace-wide key.
    const old = storage.getItem(oldKey);
    if (old !== null) {
      try {
        const value = z.object({ state: z.object({ view: z.enum(["board", "swimlane", "list", "table", "gantt"]), hiddenColumns: z.array(z.string()) }) })
          .strict().safeParse({ state: JSON.parse(old)?.state });
        if (value.success) storage.setItem(key, JSON.stringify({ ...value.data, version: 0 }));
      } catch { /* Invalid stored preferences use the defaults. */ }
    }
  }
  return createStore<IssueViewState>()(persist((set) => ({
    view: "board",
    hiddenColumns: ["cancelled"],
    propertyColumns: [],
    collapsedColumns: [],
    collapsedColumnsConfigured: false,
    expandedIssueSections: [],
    issueDetailSidebarOpen: true,
    projectList: DEFAULT_PROJECT_LIST_DISPLAY,
    ...DEFAULT_ISSUE_DISPLAY,
    filters: { workspace: {}, projects: {} },
    activeViews: { projects: {} },
    setView: view => set({ view }),
    setGroupBy: groupBy => set({ groupBy }),
    setSwimlaneBy: swimlaneBy => set({ swimlaneBy }),
    setSort: (sortBy, sortDir) => set(prev => ({
      sortBy,
      sortDir: sortDir ?? (sortBy === "updated" || sortBy === "created" ? "desc" : sortBy === "number" || sortBy === "priority" ? "asc" : prev.sortDir),
    })),
    setIncludeSubtasks: includeSubtasks => set({ includeSubtasks }),
    toggleCardProperty: prop => set(({ cardProperties }) => ({
      cardProperties: cardProperties.includes(prop)
        ? cardProperties.filter(item => item !== prop)
        : [...cardProperties, prop],
    })),
    setCardProperties: props => set({ cardProperties: [...new Set(props)] }),
    toggleColumn: statusKey => set(({ hiddenColumns }) => ({
      hiddenColumns: hiddenColumns.includes(statusKey)
        ? hiddenColumns.filter(key => key !== statusKey) : [...hiddenColumns, statusKey],
    })),
    togglePropertyColumn: propertyId => set(({ propertyColumns }) => ({
      propertyColumns: propertyColumns.includes(propertyId)
        ? propertyColumns.filter(id => id !== propertyId) : [...propertyColumns, propertyId],
    })),
    toggleCollapsedColumn: statusKey => set(({ collapsedColumns }) => ({
      collapsedColumns: collapsedColumns.includes(statusKey)
        ? collapsedColumns.filter(key => key !== statusKey) : [...collapsedColumns, statusKey],
      collapsedColumnsConfigured: true,
    })),
    setCollapsedColumns: (keys, options) => set(({ collapsedColumnsConfigured }) => ({
      collapsedColumns: [...new Set(keys)],
      collapsedColumnsConfigured: options?.configured ?? collapsedColumnsConfigured,
    })),
    setIssueSectionOpen: (section, open) => set(({ expandedIssueSections }) => ({
      expandedIssueSections: open
        ? [...new Set([...expandedIssueSections, section])]
        : expandedIssueSections.filter(value => value !== section),
    })),
    setIssueDetailSidebarOpen: issueDetailSidebarOpen => set({ issueDetailSidebarOpen }),
    toggleIssueDetailSidebar: () => set(({ issueDetailSidebarOpen }) => ({ issueDetailSidebarOpen: !issueDetailSidebarOpen })),
    setProjectListDisplay: patch => set(({ projectList }) => ({ projectList: { ...projectList, ...patch } })),
    setFilters: (projectId, next) => set(({ filters }) => ({
      filters: projectId === undefined ? { ...filters, workspace: next } :
        { ...filters, projects: { ...filters.projects, [projectId]: next } },
    })),
    applyView: (projectId, {
      id, layout, hiddenColumns, filters: next,
      groupBy, swimlaneBy, sortBy, sortDir, includeSubtasks, cardProperties,
    }) => set(({ filters, activeViews }) => ({
      view: layout,
      hiddenColumns: [...new Set(hiddenColumns)],
      groupBy: groupBy ?? DEFAULT_ISSUE_DISPLAY.groupBy,
      swimlaneBy: swimlaneBy ?? DEFAULT_ISSUE_DISPLAY.swimlaneBy,
      sortBy: sortBy ?? DEFAULT_ISSUE_DISPLAY.sortBy,
      sortDir: sortDir ?? DEFAULT_ISSUE_DISPLAY.sortDir,
      includeSubtasks: includeSubtasks ?? DEFAULT_ISSUE_DISPLAY.includeSubtasks,
      cardProperties: cardProperties ? [...new Set(cardProperties)] : DEFAULT_ISSUE_DISPLAY.cardProperties,
      filters: projectId === undefined ? { ...filters, workspace: next } :
        { ...filters, projects: { ...filters.projects, [projectId]: next } },
      activeViews: withActiveView(activeViews, projectId, id),
    })),
    setActiveView: (projectId, id) => set(({ activeViews }) => ({ activeViews: withActiveView(activeViews, projectId, id) })),
  }), {
    name: key,
    version: 1,
    storage: createJSONStorage(() => storage),
    migrate: (stored): unknown => {
      if (!stored || typeof stored !== "object" || !("cardProperties" in stored)) return stored;
      const props = stored.cardProperties;
      // Version 0 persisted even implicit defaults, in this order.
      return Array.isArray(props) && props.length === previousCardDefaults.length &&
        previousCardDefaults.every((prop, index) => prop === props[index])
        ? { ...stored, cardProperties: undefined } : stored;
    },
    partialize: ({
      view, hiddenColumns, propertyColumns, collapsedColumns, collapsedColumnsConfigured, filters, activeViews,
      groupBy, swimlaneBy, sortBy, sortDir, includeSubtasks, cardProperties, expandedIssueSections,
      issueDetailSidebarOpen, projectList,
    }) => ({
      view, hiddenColumns, propertyColumns, collapsedColumns, collapsedColumnsConfigured, filters, activeViews,
      groupBy, swimlaneBy, sortBy, sortDir, includeSubtasks, cardProperties, expandedIssueSections,
      issueDetailSidebarOpen, projectList,
    }),
    merge: (stored, current) => {
      if (!stored || typeof stored !== "object") return current;
      const raw = stored as Partial<Record<
        | "view" | "hiddenColumns" | "propertyColumns" | "collapsedColumns" | "collapsedColumnsConfigured" | "filters" | "activeViews"
        | "groupBy" | "swimlaneBy" | "sortBy" | "sortDir" | "includeSubtasks" | "cardProperties" | "expandedIssueSections"
        | "issueDetailSidebarOpen" | "projectList",
        unknown
      >>;
      const parsed = savedFilters.safeParse(raw.filters);
      const active = savedActiveViews.safeParse(raw.activeViews);
      const parsedGroupBy = groupBySchema.safeParse(raw.groupBy);
      const parsedSwimlaneBy = swimlaneBySchema.safeParse(raw.swimlaneBy);
      const parsedSortBy = sortBySchema.safeParse(raw.sortBy);
      const parsedSortDir = sortDirSchema.safeParse(raw.sortDir);
      const parsedCardProps = z.array(CardPropertyKeySchema).safeParse(raw.cardProperties);
      const parsedSections = z.array(issueSectionSchema).safeParse(raw.expandedIssueSections);
      const nextView: IssueView = raw.view === "list" || raw.view === "swimlane" || raw.view === "table" || raw.view === "gantt"
        ? raw.view : "board";
      return {
        ...current,
        filters: parsed.success ? parsed.data : current.filters,
        activeViews: active.success ? active.data : current.activeViews,
        view: nextView,
        groupBy: parsedGroupBy.success ? parsedGroupBy.data : current.groupBy,
        swimlaneBy: parsedSwimlaneBy.success ? parsedSwimlaneBy.data : current.swimlaneBy,
        sortBy: parsedSortBy.success ? parsedSortBy.data : current.sortBy,
        sortDir: parsedSortDir.success ? parsedSortDir.data : current.sortDir,
        includeSubtasks: typeof raw.includeSubtasks === "boolean" ? raw.includeSubtasks : current.includeSubtasks,
        cardProperties: parsedCardProps.success ? [...new Set(parsedCardProps.data)] : current.cardProperties,
        expandedIssueSections: parsedSections.success ? [...new Set(parsedSections.data)] : current.expandedIssueSections,
        issueDetailSidebarOpen: typeof raw.issueDetailSidebarOpen === "boolean"
          ? raw.issueDetailSidebarOpen : current.issueDetailSidebarOpen,
        projectList: parseProjectListDisplay(raw.projectList),
        hiddenColumns: Array.isArray(raw.hiddenColumns) && raw.hiddenColumns.every(k => typeof k === "string")
          ? [...new Set(raw.hiddenColumns)] : current.hiddenColumns,
        propertyColumns: Array.isArray(raw.propertyColumns) && raw.propertyColumns.every(k => typeof k === "string")
          ? [...new Set(raw.propertyColumns)] : current.propertyColumns,
        collapsedColumns: Array.isArray(raw.collapsedColumns) && raw.collapsedColumns.every(k => typeof k === "string")
          ? [...new Set(raw.collapsedColumns)] : current.collapsedColumns,
        collapsedColumnsConfigured: typeof raw.collapsedColumnsConfigured === "boolean"
          ? raw.collapsedColumnsConfigured : current.collapsedColumnsConfigured,
      };
    },
  }));
}
