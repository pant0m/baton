"use client";

import { createIssueViewStore, type StorageAdapter } from "@baton/core";
import { createContext, useContext, useState, useSyncExternalStore, type ReactNode } from "react";

type Store = ReturnType<typeof createIssueViewStore>;
const IssueViews = createContext<((workspaceId: string) => Store) | null>(null);

export function IssueViewProvider({ storage, children }: { storage: StorageAdapter; children: ReactNode }) {
  const [getStore] = useState(() => {
    const workspaces = new Map<string, Store>();
    return (workspaceId: string) => {
      const existing = workspaces.get(workspaceId);
      if (existing) return existing;
      const store = createIssueViewStore(storage, workspaceId);
      workspaces.set(workspaceId, store);
      return store;
    };
  });
  return <IssueViews.Provider value={getStore}>{children}</IssueViews.Provider>;
}

export function useIssueView(workspaceId: string) {
  const getStore = useContext(IssueViews);
  if (!getStore) throw new Error("IssueViewProvider is required");
  const store = getStore(workspaceId);
  return useSyncExternalStore(store.subscribe, store.getState, store.getInitialState);
}
