import { createJSONStorage, persist } from "zustand/middleware";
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
  filters: {
    workspace: IssueViewFilters;
    projects: Readonly<Record<string, IssueViewFilters | undefined>>;
  };
  setView(view: IssueView): void;
  toggleColumn(statusKey: string): void;
  setFilters(projectId: string | undefined, filters: IssueViewFilters): void;
};

export function createIssueViewStore(storage: StorageAdapter, workspaceId: string) {
  return createStore<IssueViewState>()(persist((set) => ({
    view: "board",
    hiddenColumns: ["cancelled"],
    filters: { workspace: {}, projects: {} },
    setView: view => set({ view }),
    toggleColumn: statusKey => set(({ hiddenColumns }) => ({
      hiddenColumns: hiddenColumns.includes(statusKey)
        ? hiddenColumns.filter(key => key !== statusKey) : [...hiddenColumns, statusKey],
    })),
    setFilters: (projectId, next) => set(({ filters }) => ({
      filters: projectId === undefined ? { ...filters, workspace: next } :
        { ...filters, projects: { ...filters.projects, [projectId]: next } },
    })),
  }), {
    name: `baton.issue-view.${workspaceId}`,
    storage: createJSONStorage(() => storage),
    partialize: ({ view, hiddenColumns }) => ({ view, hiddenColumns }),
    merge: (stored, current) => {
      if (!stored || typeof stored !== "object") return current;
      const { view, hiddenColumns } = stored as Partial<Record<"view" | "hiddenColumns", unknown>>;
      return {
        ...current,
        view: view === "list" ? "list" : "board",
        hiddenColumns: Array.isArray(hiddenColumns) && hiddenColumns.every(key => typeof key === "string")
          ? [...new Set(hiddenColumns)] : current.hiddenColumns,
      };
    },
  }));
}
