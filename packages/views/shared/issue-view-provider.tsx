"use client";

import {
  assigneePickScopeKey, createAssigneePicksStore, createIssueViewStore, createMemoryStorage, rankAssigneePicks,
  type AssigneePick, type StorageAdapter,
} from "@baton/core";
import { QueryClientContext, type QueryClient } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useMemo, useState, useSyncExternalStore, type ReactNode } from "react";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";

type Store = ReturnType<typeof createIssueViewStore>;
export type AssigneePicksStore = ReturnType<typeof createAssigneePicksStore>;

const IssueViews = createContext<((workspaceId: string, userId: string) => Store) | null>(null);
const AssigneePicks = createContext<AssigneePicksStore | null>(null);

const fallbackPicksByClient = new WeakMap<QueryClient, AssigneePicksStore>();
const defaultFallbackPicksStore = createAssigneePicksStore(createMemoryStorage());
const EMPTY_PICKS: readonly AssigneePick[] = [];
const noopSubscribe = () => () => {};
const nullSnapshot = () => null;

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
  const [picksStore] = useState(() => createAssigneePicksStore(storage));
  return (
    <IssueViews.Provider value={getStore}>
      <AssigneePicks.Provider value={picksStore}>{children}</AssigneePicks.Provider>
    </IssueViews.Provider>
  );
}

export function useIssueView(workspaceId: string) {
  const { me } = useAuth();
  const getStore = useContext(IssueViews);
  if (!getStore) throw new Error("IssueViewProvider is required");
  const store = getStore(workspaceId, me.user.id);
  return useSyncExternalStore(store.subscribe, store.getState, store.getInitialState);
}

/** Reads the workspace issue view store when mounted inside `IssueViewProvider`, or returns `null` in isolated shells/tests. */
export function useOptionalIssueView(workspaceId: string) {
  const { me } = useAuth();
  const getStore = useContext(IssueViews);
  const store = getStore ? getStore(workspaceId, me.user.id) : null;
  return useSyncExternalStore(
    store ? store.subscribe : noopSubscribe,
    store ? store.getState : nullSnapshot,
    store ? store.getInitialState : nullSnapshot,
  );
}

export function useAssigneePicksStore(): AssigneePicksStore {
  const store = useContext(AssigneePicks);
  const client = useContext(QueryClientContext);
  if (store) return store;
  if (client) {
    let fallback = fallbackPicksByClient.get(client);
    if (!fallback) {
      fallback = createAssigneePicksStore(createMemoryStorage());
      fallbackPicksByClient.set(client, fallback);
    }
    return fallback;
  }
  return defaultFallbackPicksStore;
}

export function useWorkspaceAssigneePicks() {
  const { me } = useAuth();
  const { id: workspaceId } = useWorkspace();
  const store = useAssigneePicksStore();
  const userId = me.user.id;
  const scopeKey = assigneePickScopeKey(userId, workspaceId);
  const picks = useSyncExternalStore(
    store.subscribe,
    () => {
      const { scopes } = store.getState();
      return Object.hasOwn(scopes, scopeKey) ? (scopes[scopeKey] ?? EMPTY_PICKS) : EMPTY_PICKS;
    },
    () => EMPTY_PICKS,
  );
  const recentPicks = useMemo(() => rankAssigneePicks(picks), [picks]);
  const recordPick = useCallback(
    (pick: AssigneePick) => {
      store.getState().recordPick(userId, workspaceId, pick);
    },
    [store, userId, workspaceId],
  );
  return { recentPicks, recordPick, store };
}
