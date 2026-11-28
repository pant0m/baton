"use client";

import { createIssueViewStore, type StorageAdapter } from "@baton/core";
import { useAuth } from "../platform/auth-context";
import { createContext, useContext, useState, useSyncExternalStore, type ReactNode } from "react";

type Store = ReturnType<typeof createIssueViewStore>;
const IssueViews = createContext<((workspaceId: string, userId: string) => Store) | null>(null);

export function IssueViewProvider({ storage, children }: { storage: StorageAdapter; children: ReactNode }) {
  const [getStore] = useState(() => {
    const workspaces = new Map<string, Store>();
    return (workspaceId: string, userId: string) => {
      const key = `${workspaceId}.${userId}`;
      const existing = workspaces.get(key);
      if (existing) return existing;
      const store = createIssueViewStore(storage, workspaceId, userId);
      workspaces.set(key, store);
      return store;
    };
  });
  return <IssueViews.Provider value={getStore}>{children}</IssueViews.Provider>;
}

export function useIssueView(workspaceId: string) {
  const { me } = useAuth();
  const getStore = useContext(IssueViews);
  if (!getStore) throw new Error("IssueViewProvider is required");
  const store = getStore(workspaceId, me.user.id);
  return useSyncExternalStore(store.subscribe, store.getState, store.getInitialState);
}
