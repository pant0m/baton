import type { StorageAdapter } from "@baton/core";

/** The browser's local storage. Reads return nothing and writes are dropped when storage is blocked or full. */
export const localBrowserStorage: StorageAdapter = {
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
      // Callers keep their state in memory.
    }
  },
  removeItem(key) {
    try {
      globalThis.localStorage?.removeItem(key);
    } catch {
      // Nothing was saved when storage is unavailable.
    }
  },
};
