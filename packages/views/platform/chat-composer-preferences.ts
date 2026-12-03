"use client";

import { createChatComposerPreferencesStore } from "@baton/core";
import { useSyncExternalStore } from "react";

// These preferences still work for the current session when local storage is unavailable.
export const chatComposerPreferences = createChatComposerPreferencesStore({
  getItem(key) {
    try {
      return globalThis.localStorage?.getItem(key) ?? null;
    } catch {
      return null;
    }
  },
  setItem(key, value) {
    try {
      globalThis.localStorage?.setItem(key, value);
    } catch {
      // The store has already updated in memory.
    }
  },
  removeItem(key) {
    globalThis.localStorage?.removeItem(key);
  },
});

export function useChatComposerPreferences<T>(select: (state: ReturnType<typeof chatComposerPreferences.getState>) => T): T {
  return useSyncExternalStore(
    chatComposerPreferences.subscribe,
    () => select(chatComposerPreferences.getState()),
    () => select(chatComposerPreferences.getInitialState()),
  );
}
