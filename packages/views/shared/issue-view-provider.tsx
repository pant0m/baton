"use client";

import {
  assigneePickScopeKey, commentDraftKey, createAssigneePicksStore, createCommentDraftStore,
  createIssueDescriptionDraftStore, createIssueViewStore, createMemoryStorage, rankAssigneePicks,
  type AssigneePick, type StorageAdapter,
} from "@baton/core";
import { QueryClientContext, type QueryClient } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useMemo, useState, useSyncExternalStore, type ReactNode } from "react";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";

type Store = ReturnType<typeof createIssueViewStore>;
export type AssigneePicksStore = ReturnType<typeof createAssigneePicksStore>;
export type CommentDraftStore = ReturnType<typeof createCommentDraftStore>;

const DraftStorage = createContext<StorageAdapter | null>(null);
const IssueViews = createContext<((workspaceId: string, userId: string) => Store) | null>(null);
const AssigneePicks = createContext<AssigneePicksStore | null>(null);
const CommentDrafts = createContext<((workspaceId: string, userId: string) => CommentDraftStore) | null>(null);

const fallbackPicksByClient = new WeakMap<QueryClient, AssigneePicksStore>();
const defaultFallbackPicksStore = createAssigneePicksStore(createMemoryStorage());
const fallbackDraftsByClient = new WeakMap<QueryClient, Map<string, CommentDraftStore>>();
const defaultFallbackDraftStore = createCommentDraftStore(createMemoryStorage(), { userId: "default", workspaceId: "default" });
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
  const [getDraftStore] = useState(() => {
    const stores = new Map<string, CommentDraftStore>();
    return (workspaceId: string, userId: string) => {
      const key = `${workspaceId}.${userId}`;
      const existing = stores.get(key);
      if (existing) return existing;
      const store = createCommentDraftStore(storage, { userId, workspaceId });
      stores.set(key, store);
      return store;
    };
  });
  const [picksStore] = useState(() => createAssigneePicksStore(storage));
  return (
    <IssueViews.Provider value={getStore}>
      <CommentDrafts.Provider value={getDraftStore}>
        <DraftStorage.Provider value={storage}>
          <AssigneePicks.Provider value={picksStore}>{children}</AssigneePicks.Provider>
        </DraftStorage.Provider>
      </CommentDrafts.Provider>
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

export function useCommentDraftStore(): CommentDraftStore {
  const { me } = useAuth();
  const { id: workspaceId } = useWorkspace();
  const getStore = useContext(CommentDrafts);
  const client = useContext(QueryClientContext);
  if (getStore) return getStore(workspaceId, me.user.id);
  if (client) {
    let map = fallbackDraftsByClient.get(client);
    if (!map) {
      map = new Map<string, CommentDraftStore>();
      fallbackDraftsByClient.set(client, map);
    }
    const key = `${workspaceId}.${me.user.id}`;
    let fallback = map.get(key);
    if (!fallback) {
      fallback = createCommentDraftStore(createMemoryStorage(), { userId: me.user.id, workspaceId });
      map.set(key, fallback);
    }
    return fallback;
  }
  return defaultFallbackDraftStore;
}

export function useCommentDraft(issueId: string, replyToId?: string) {
  const store = useCommentDraftStore();
  const key = commentDraftKey(issueId, replyToId);
  const readDraft = useCallback(() => store.getState().getDraft(key), [store, key]);
  const saveDraft = useCallback((body: string) => {
    store.getState().setDraft(key, body);
  }, [store, key]);
  const clearDraft = useCallback(() => {
    store.getState().clearDraft(key);
  }, [store, key]);
  return { readDraft, saveDraft, clearDraft };
}

export function useIssueDescriptionDrafts() {
  const { me } = useAuth();
  const { id } = useWorkspace();
  const storage = useContext(DraftStorage);
  return useMemo(() => createIssueDescriptionDraftStore(storage ?? createMemoryStorage(), me.user.id, id), [storage, me.user.id, id]);
}
