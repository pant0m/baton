"use client";

import {
  chatDraftStorageKey,
  createChatDraftStore,
  type ChatDraftScope,
  type ChatDraftState,
  type ChatDraftStore,
  type StorageAdapter,
} from "@baton/core";
import { createContext, createElement, useContext, useState, useSyncExternalStore, type ReactNode } from "react";

type StoreGetter = (scope: ChatDraftScope) => ChatDraftStore;

const ChatDraftsContext = createContext<StoreGetter | null>(null);

export function ChatDraftProvider({ storage, children }: { storage: StorageAdapter; children: ReactNode }) {
  const [getStore] = useState<StoreGetter>(() => {
    const stores = new Map<string, ChatDraftStore>();
    return (scope: ChatDraftScope) => {
      const key = chatDraftStorageKey(scope);
      const existing = stores.get(key);
      if (existing) return existing;
      const store = createChatDraftStore(storage, scope);
      stores.set(key, store);
      return store;
    };
  });

  return createElement(ChatDraftsContext.Provider, { value: getStore }, children);
}

export function useChatDraftScopeStore(scope: ChatDraftScope): ChatDraftStore {
  const getStore = useContext(ChatDraftsContext);
  if (!getStore) throw new Error("ChatDraftProvider is required");
  return getStore(scope);
}

export function useChatDraftStore<T>(scope: ChatDraftScope, selector: (state: ChatDraftState) => T): T {
  const store = useChatDraftScopeStore(scope);
  return useSyncExternalStore(
    store.subscribe,
    () => selector(store.getState()),
    () => selector(store.getInitialState()),
  );
}
