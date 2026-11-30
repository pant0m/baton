import { createJSONStorage, persist } from "zustand/middleware";
import { z } from "zod";
import { createStore } from "zustand/vanilla";
import type { StorageAdapter } from "../platform/storage";
import type { IssueListFilters } from "./schema";

export type IssueView = "board" | "list";
export type IssueViewFilters = Pick<IssueListFilters, "projectId" | "assignee" | "priority" | "labelId" | "q"> & {
  statusKey?: readonly string[];
};

export type IssueViewState = {
  view: IssueView;
  hiddenColumns: readonly string[];
  collapsedColumns: readonly string[];
  collapsedColumnsConfigured: boolean;
  chiefSplitOpen: boolean;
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
  toggleColumn(statusKey: string): void;
  toggleCollapsedColumn(statusKey: string): void;
  setCollapsedColumns(keys: readonly string[], options?: { configured?: boolean }): void;
  setChiefSplitOpen(open: boolean): void;
  toggleChiefSplitOpen(): void;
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
};

const savedFilter = z.object({
  projectId: z.string().optional(), labelId: z.string().optional(), q: z.string().optional(),
  statusKey: z.array(z.string()).optional(), priority: z.enum(["none", "low", "medium", "high", "urgent"]).optional(),
  assignee: z.union([z.literal("none"), z.templateLiteral([z.enum(["member", "agent", "squad"]), ":", z.string()])]).optional(),
});
const savedFilters = z.object({ workspace: savedFilter, projects: z.record(z.string(), savedFilter) });
const savedActiveViews = z.object({ workspace: z.string().optional(), projects: z.record(z.string(), z.string()) });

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
        const value = z.object({ state: z.object({ view: z.enum(["board", "list"]), hiddenColumns: z.array(z.string()) }) })
          .strict().safeParse({ state: JSON.parse(old)?.state });
        if (value.success) storage.setItem(key, JSON.stringify({ ...value.data, version: 0 }));
      } catch { /* Invalid stored preferences use the defaults. */ }
    }
  }
  return createStore<IssueViewState>()(persist((set) => ({
    view: "board",
    hiddenColumns: ["cancelled"],
    collapsedColumns: [],
    collapsedColumnsConfigured: false,
    chiefSplitOpen: false,
    filters: { workspace: {}, projects: {} },
    activeViews: { projects: {} },
    setView: view => set({ view }),
    toggleColumn: statusKey => set(({ hiddenColumns }) => ({
      hiddenColumns: hiddenColumns.includes(statusKey)
        ? hiddenColumns.filter(key => key !== statusKey) : [...hiddenColumns, statusKey],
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
    setChiefSplitOpen: open => set({ chiefSplitOpen: open }),
    toggleChiefSplitOpen: () => set(({ chiefSplitOpen }) => ({ chiefSplitOpen: !chiefSplitOpen })),
    setFilters: (projectId, next) => set(({ filters }) => ({
      filters: projectId === undefined ? { ...filters, workspace: next } :
        { ...filters, projects: { ...filters.projects, [projectId]: next } },
    })),
    applyView: (projectId, { id, layout, hiddenColumns, filters: next }) => set(({ filters, activeViews }) => ({
      view: layout,
      hiddenColumns: [...new Set(hiddenColumns)],
      filters: projectId === undefined ? { ...filters, workspace: next } :
        { ...filters, projects: { ...filters.projects, [projectId]: next } },
      activeViews: withActiveView(activeViews, projectId, id),
    })),
    setActiveView: (projectId, id) => set(({ activeViews }) => ({ activeViews: withActiveView(activeViews, projectId, id) })),
  }), {
    name: key,
    storage: createJSONStorage(() => storage),
    partialize: ({
      view, hiddenColumns, collapsedColumns, collapsedColumnsConfigured, chiefSplitOpen, filters, activeViews,
    }) => ({
      view, hiddenColumns, collapsedColumns, collapsedColumnsConfigured, chiefSplitOpen, filters, activeViews,
    }),
    merge: (stored, current) => {
      if (!stored || typeof stored !== "object") return current;
      const {
        view, hiddenColumns, collapsedColumns, collapsedColumnsConfigured, chiefSplitOpen, filters, activeViews,
      } = stored as Partial<Record<
        "view" | "hiddenColumns" | "collapsedColumns" | "collapsedColumnsConfigured" | "chiefSplitOpen" | "filters" | "activeViews",
        unknown
      >>;
      const parsed = savedFilters.safeParse(filters);
      const active = savedActiveViews.safeParse(activeViews);
      return {
        ...current,
        filters: parsed.success ? parsed.data : current.filters,
        activeViews: active.success ? active.data : current.activeViews,
        view: view === "list" ? "list" : "board",
        hiddenColumns: Array.isArray(hiddenColumns) && hiddenColumns.every(key => typeof key === "string")
          ? [...new Set(hiddenColumns)] : current.hiddenColumns,
        collapsedColumns: Array.isArray(collapsedColumns) && collapsedColumns.every(key => typeof key === "string")
          ? [...new Set(collapsedColumns)] : current.collapsedColumns,
        collapsedColumnsConfigured: typeof collapsedColumnsConfigured === "boolean"
          ? collapsedColumnsConfigured : current.collapsedColumnsConfigured,
        chiefSplitOpen: typeof chiefSplitOpen === "boolean" ? chiefSplitOpen : current.chiefSplitOpen,
      };
    },
  }));
}
