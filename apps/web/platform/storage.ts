import { createMemoryStorage, type StorageAdapter } from "@baton/core";

export function createBrowserStorage(): StorageAdapter {
  const memory = createMemoryStorage();
  if (typeof window === "undefined") return memory;

  let storage: Storage | null;
  try {
    storage = window.localStorage;
  } catch {
    return memory;
  }

  return {
    getItem(key) {
      if (storage) {
        try {
          const value = storage.getItem(key);
          if (value === null) memory.removeItem(key);
          else memory.setItem(key, value);
          return value;
        } catch {
          storage = null;
        }
      }
      return memory.getItem(key);
    },
    setItem(key, value) {
      memory.setItem(key, value);
      try {
        storage?.setItem(key, value);
      } catch {
        storage = null;
      }
    },
    removeItem(key) {
      memory.removeItem(key);
      try {
        storage?.removeItem(key);
      } catch {
        storage = null;
      }
    },
  };
}
